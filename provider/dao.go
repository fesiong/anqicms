package provider

import (
	"errors"
	"fmt"
	"log"
	"os"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"gorm.io/driver/mysql"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
	"gorm.io/gorm/schema"
	"kandaoni.com/anqicms/config"
	"kandaoni.com/anqicms/library"
	"kandaoni.com/anqicms/library/dialect"
	"kandaoni.com/anqicms/model"
)

var defaultDB *gorm.DB
var defaultLogger = logger.New(log.New(os.Stdout, "\r\n", log.LstdFlags), logger.Config{
	SlowThreshold:             500 * time.Millisecond,
	LogLevel:                  logger.Warn,
	IgnoreRecordNotFoundError: true,
	Colorful:                  false,
})

func SetDefaultDB(db *gorm.DB) {
	defaultDB = db
}

func GetDefaultDB() *gorm.DB {
	if defaultDB == nil {
		if config.Server.Mysql.Database != "" {
			db, err := InitDB(&config.Server.Mysql)
			if err != nil {
				fmt.Println("Failed To Connect Database: ", err.Error())
				library.DebugLog(config.ExecPath, "error.log", time.Now().Format("2006-01-02 15:04:05"), "连接数据库失败", err.Error())
				os.Exit(-1)
			}
			defaultDB = db
		}
	}

	return defaultDB
}

// mysqlDSN 拼 DSN。database 传空串表示"只连服务不选库"（建库前用）。
//
// ⚠️ timeout=10s 是**拨号**超时，必须有。过去没有它时，某个站点的库所在主机
// 不可达（防火墙丢包、容器网络不通）会按内核 TCP 重传节奏耗到 2 分钟才报错，
// 而初始化是逐个站点串行遍历的 —— N 个坏站点就能把"端口迟迟不开"拖成 2N 分钟，
// 日志里还只有一句连不上，完全看不出是超时等待。
//
// readTimeout / writeTimeout 故意**不设**：3.8.0 的商品属性回填是一条
// `INSERT INTO archive_products ... SELECT ... FROM archives`，
// 万行库上本来就要跑几分钟，加读超时会把正常升级直接打断。
func mysqlDSN(cfg *config.MysqlConfig, database string) string {
	return fmt.Sprintf("%s:%s@tcp(%s:%d)/%s?charset=utf8mb4&parseTime=True&loc=Local&timeout=10s",
		cfg.User, cfg.Password, cfg.Host, cfg.Port, database)
}

// InitDB keeps the historical signature. Driver selection is explicit:
// "postgres" takes the new branch; ""/"mysql" (and legacy configs without a
// driver field) keep the old MySQL body in initMySQLDB untouched (R1).
func InitDB(cfg *config.MysqlConfig) (*gorm.DB, error) {
	if cfg == nil {
		return nil, fmt.Errorf("database config is nil")
	}
	// Reject unknown drivers instead of silently falling through to MySQL
	// (site-level configs come from the websites table and are not validated
	// at process start).
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	switch cfg.Kind() {
	case config.DriverPostgres:
		return initPostgresDB(cfg)
	default:
		return initMySQLDB(cfg)
	}
}

// initPostgresDB mirrors the connection lifecycle of the MySQL path but uses
// dialect helpers for error classification, database creation and pool hints.
func initPostgresDB(cfg *config.MysqlConfig) (db *gorm.DB, err error) {
	defer func() {
		if err != nil {
			library.DebugLog(config.ExecPath, "error.log", time.Now().Format("2006-01-02 15:04:05"), "连接数据库失败", err.Error())
		}
	}()

	var gormCfg = &gorm.Config{
		DisableForeignKeyConstraintWhenMigrating: true,
		PrepareStmt:                              false,
		PrepareStmtMaxSize:                       10000,
		PrepareStmtTTL:                           15 * time.Minute,
		Logger:                                   defaultLogger,
	}
	openOnce := func(database string) (*gorm.DB, error) {
		// P2 finding: with PreferSimpleProtocol the pgx driver cannot see the
		// target column type and encodes driver.Valuer []byte results (the many
		// json.Marshal-based columns) as bytea hex ("\\x7b..." stored in a text
		// column). The extended protocol lets PG resolve the parameter as text,
		// so []byte is sent verbatim, matching MySQL behaviour.
		base := postgres.New(postgres.Config{
			DSN: postgresDSN(cfg, database),
		})
		pgBase, ok := base.(*postgres.Dialector)
		if !ok {
			return nil, fmt.Errorf("unexpected PostgreSQL dialector type %T", base)
		}
		return gorm.Open(pgDialector{Dialector: *pgBase}, gormCfg)
	}
	// P4/S3.8: max_connections is instance-wide (default 100); during startup
	// several sites connect concurrently and external clients may already hold
	// slots. Retry the typed 53300 rejection a few times instead of failing
	// the site immediately (a site that still cannot connect is recorded by
	// the startup gate and serves 503, never a panic).
	open := func(database string) (*gorm.DB, error) {
		var lastErr error
		for attempt := 0; attempt < 4; attempt++ {
			db, err := openOnce(database)
			if err == nil {
				return db, nil
			}
			lastErr = err
			if !dialect.IsTooManyConnections(err) {
				return nil, err
			}
			time.Sleep(time.Duration(attempt+1) * 250 * time.Millisecond)
		}
		return nil, lastErr
	}

	db, err = open(cfg.Database)
	if err != nil {
		// R1 trade-off: the MySQL copy below deliberately keeps its literal
		// "1049" check; only this PostgreSQL copy uses dialect classification.
		if !dialect.IsNoDatabase(err) {
			return nil, err
		}
		maintenanceDB, openErr := open("postgres")
		if openErr != nil {
			return nil, openErr
		}
		if err = dialect.Of(maintenanceDB).CreateDatabase(maintenanceDB, cfg.Database); err != nil {
			return nil, fmt.Errorf("create PostgreSQL database %q failed (role needs CREATEDB privilege): %w", cfg.Database, err)
		}
		db, err = open(cfg.Database)
		if err != nil {
			return nil, err
		}
	}

	sqlDB, err := db.DB()
	if err != nil {
		return nil, err
	}
	hints, err := dialect.Of(db).QueryPoolSettings(sqlDB)
	if err != nil {
		return nil, err
	}
	// Per-instance budget (spec §3.8): divide the instance allowance across
	// the sites known to the default database (1 during first install) unless
	// server.pg_max_open_conns overrides it.
	hints = dialect.PGPoolBudget(hints.ServerMaxConnections, hints.ServerReservedConnections,
		expectedSitesForPool(db), config.Server.Server.PGMaxOpenConns)
	sqlDB.SetMaxIdleConns(hints.MaxIdle)
	sqlDB.SetMaxOpenConns(hints.MaxOpen)
	sqlDB.SetConnMaxLifetime(hints.ConnMaxLifetime)
	sqlDB.SetConnMaxIdleTime(hints.ConnMaxIdleTime)

	// Keep the plugin on both engines; spec S4/R-4 strips identity from the two
	// manual-ID tables instead of changing this registration.
	err = db.Use(&model.NextArchiveIdPlugin{})
	if err != nil {
		return nil, err
	}
	return db, nil
}

// initMySQLDB is the pre-dual-engine InitDB body, moved verbatim (R1).
func initMySQLDB(cfg *config.MysqlConfig) (*gorm.DB, error) {
	var db *gorm.DB
	var err error
	var gormCfg = &gorm.Config{
		DisableForeignKeyConstraintWhenMigrating: true,
		PrepareStmt:                              false,
		PrepareStmtMaxSize:                       10000, // 默认设置1w
		PrepareStmtTTL:                           15 * time.Minute,
		Logger:                                   defaultLogger,
	}
	cfgUrl := mysqlDSN(cfg, cfg.Database)
	db, err = gorm.Open(mysql.Open(cfgUrl), gormCfg)
	if err != nil {
		if strings.Contains(err.Error(), "1049") {
			url2 := mysqlDSN(cfg, "")
			db, err = gorm.Open(mysql.Open(url2), gormCfg)
			if err != nil {
				return nil, err
			}
			err = db.Exec(fmt.Sprintf("CREATE DATABASE %s DEFAULT CHARACTER SET utf8mb4", cfg.Database)).Error
			if err != nil {
				return nil, err
			}
			//重新连接db
			db, err = gorm.Open(mysql.Open(cfgUrl), gormCfg)
			if err != nil {
				return nil, err
			}
		} else {
			return nil, err
		}
	}
	sqlDB, err := db.DB()
	if err != nil {
		return nil, err
	}
	// 连接池设置 — 通过方言读取服务端系统变量自动配置（MySQL: SHOW VARIABLES）。
	hints, err := dialect.Of(db).QueryPoolSettings(sqlDB)
	if err != nil {
		return nil, err
	}
	sqlDB.SetMaxIdleConns(hints.MaxIdle)
	sqlDB.SetMaxOpenConns(hints.MaxOpen)
	sqlDB.SetConnMaxLifetime(hints.ConnMaxLifetime)
	sqlDB.SetConnMaxIdleTime(hints.ConnMaxIdleTime)
	err = db.Use(&model.NextArchiveIdPlugin{})
	if err != nil {
		return nil, err
	}
	return db, nil
}

// expectedSitesForPool returns how many sites share this PostgreSQL instance.
// Called from initPostgresDB before AutoMigrateDB may have created the
// websites table, so a missing table/row simply means "one site".
func expectedSitesForPool(db *gorm.DB) int {
	if db == nil || !db.Migrator().HasTable(&model.Website{}) {
		return 1
	}
	var n int64
	if err := db.Model(&model.Website{}).Count(&n).Error; err != nil || n < 1 {
		return 1
	}
	return int(n)
}

func AutoMigrateDB(db *gorm.DB, force bool) error {
	if !force {
		var lastVersion string
		db.Model(&model.Setting{}).Where(dialect.Of(db).QuoteIdent("key")+" = ?", LastRunVersionKey).Pluck("value", &lastVersion)
		if lastVersion != config.Version {
			force = true
		}
	}
	if force {
		d := dialect.Of(db)
		// 强制转换archive表的title字段
		forceChangeArchiveTitle(db)

		// users.phone_verified 是后加列：记录迁移前是否已存在，列刚建出来时做一次
		// 历史数据回填（已绑定手机号按已验证处理），之后由业务代码明确维护。
		hadUserPhoneVerified := db.Migrator().HasTable(&model.User{}) &&
			db.Migrator().HasColumn(&model.User{}, "phone_verified")
		// 自动迁移数据库
		models := migrationModels()
		if err := migrateVideoTaskTimeColumns(db); err != nil {
			return fmt.Errorf("convert video_tasks timestamps: %w", err)
		}
		// 迁移前先把 `type:varchar(32) not null` 这类写法规范化。全仓 752 列把
		// 非空写进了类型字符串，gorm 因此认为模型可空、库列非空，每次迁移都会为
		// 它们发一批"改完不变"的 ALTER（实测单站点一轮 660 条 / 193 秒）。
		// 详见 normalizeSchemaFieldNullability 的注释。
		if n := normalizeModelFieldNullability(db, models); n > 0 {
			log.Printf("迁移前规范化非空标记：%d 个字段（消除空转 ALTER）", n)
		}
		// PostgreSQL 的索引名是 schema 级唯一，MySQL 是表级唯一；重名的
		// `index:idx_created_time` 在 PG 上会被 CREATE INDEX IF NOT EXISTS
		// 静默跳过。迁移前把重名索引改成带表名的名字（仅 PG，MySQL 零改动）。
		if n := normalizePGIndexNames(db, models); n > 0 {
			log.Printf("迁移前规范化 PG 索引名：%d 个字段", n)
		}
		//自动迁移数据库
		// MySQL's TableOptions() is exactly "DEFAULT CHARSET=utf8mb4"; PostgreSQL returns "".
		err := db.Set("gorm:table_options", d.TableOptions()).AutoMigrate(models...)

		// 1061「Duplicate key name」在目标唯一索引已被建好时是"意图已达成"，
		// 不该让整站迁移失败并留下半初始化站点。详见 isBenignDuplicateUniqueIndex。
		if isBenignDuplicateUniqueIndex(db, models, err) {
			log.Printf("唯一索引已存在，忽略重复创建：%v", err)
			err = nil
		}

		if err != nil {
			log.Println("migrate table error ", err)
			return err
		}
		// S4/R-4: archives / archive_drafts use explicit IDs from NextArchiveIdPlugin.
		// The dialector suppresses identity at DDL time; this idempotent cleanup
		// also repairs databases created before that wrapper existed. No-op on MySQL.
		if err := dropManualArchiveIDIdentity(db); err != nil {
			log.Println("drop manual archive id identity error ", err)
			return err
		}
		// ai_article_plans 的唯一索引不能交给 gorm AutoMigrate 按模型 tag 创建：
		// (type, keyword, place_id) 在 utf8mb4 下是 1005 字节，会超过 MyISAM 1000 /
		// InnoDB COMPACT 767 上限直接报 1071。这里统一按 keyword_hash 摘要列显式迁移，
		// 同时负责回填历史行、纠正同名旧索引/前缀索引（详见 ensureAiArticlePlanSchema）。
		if err := ensureAiArticlePlanSchema(db); err != nil {
			log.Println("migrate ai_article_plans schema error ", err)
			return err
		}
		// users.email_key 生成列 + 唯一索引（并发注册/改绑同邮箱的数据库级兜底）。
		// 生成列无法用 gorm tag 表达，按 ensureAiArticlePlanSchema 先例在 AutoMigrate 后幂等补齐。
		if err := ensureUserEmailKeySchema(db); err != nil {
			log.Println("migrate users email_key schema error ", err)
			return err
		}
		// 旧版默认「购物车召回」模板引用 item.Title（实际字段为 item.Archive.Title），
		// 已保存旧默认模板的站点升级时幂等替换为新默认内容；自定义模板不改写。
		if err := migrateStoredRecoverCartTemplate(db); err != nil {
			log.Println("migrate stored recover_abandoned_cart template error ", err)
		}
		// 下面两项是只跑一次的历史数据回填，AutoMigrate 只加列不回填数据。
		if !hadUserPhoneVerified {
			if err := backfillUserPhoneVerified(db); err != nil {
				log.Println("回填 users.phone_verified 失败：", err)
			}
		}
		if err := (&Website{DB: db}).backfillModuleKind(); err != nil {
			log.Println("回填 modules.kind 失败：", err)
		}
		// 循环所有表，逐个删除 deleted_at
		for _, table := range models {
			// 检查表是否有 deleted_at 列
			if db.Migrator().HasColumn(table, "deleted_at") {
				// QuoteIdent keeps the MySQL predicate byte-for-byte identical and emits
				// the PostgreSQL double-quoted form.
				db.Unscoped().Where(d.QuoteIdent("deleted_at") + " is not null").Delete(table)
				_ = db.Migrator().DropColumn(table, "deleted_at")
			}
		}
		// 转换archives的草稿部分数据到archive_drafts
		if db.Migrator().HasColumn(&model.Archive{}, "status") {
			archiveColumns, err1 := getColumns(db, &model.Archive{})
			draftColumns, err2 := getColumns(db, &model.ArchiveDraft{})
			// 取得交集
			var columns []string
			if err1 == nil && err2 == nil {
				seen := make(map[string]bool)
				for _, column := range archiveColumns {
					seen[column] = true
				}
				for _, column := range draftColumns {
					if seen[column] {
						columns = append(columns, column)
					}
				}
			}
			columnString := joinQuotedIdents(d, columns)
			db.Exec("INSERT INTO "+d.QuoteIdent("archive_drafts")+
				" (?) SELECT ? FROM "+d.QuoteIdent("archives")+
				" WHERE "+d.QuoteIdent("status")+" != 1",
				gorm.Expr(columnString), gorm.Expr(columnString))
			db.Where(d.QuoteIdent("status") + " != 1").Delete(model.Archive{})
			_ = db.Migrator().DropColumn(&model.Archive{}, "status")
		}
		if db.Migrator().HasColumn(&model.Archive{}, "flag") {
			var tinyArcs []struct {
				Id   int64  `json:"id"`
				Flag string `json:"flag"`
			}
			db.Model(&model.Archive{}).Where("flag IS NOT NULL AND flag != ''").Scan(&tinyArcs)
			for _, tinyArc := range tinyArcs {
				if len(tinyArc.Flag) == 0 {
					continue
				}
				flags := strings.Split(tinyArc.Flag, ",")
				for _, flag := range flags {
					if len(flag) == 0 {
						continue
					}
					arcFlag := model.ArchiveFlag{
						Flag:      flag,
						ArchiveId: tinyArc.Id,
					}
					db.Model(&model.ArchiveFlag{}).Where(d.QuoteIdent("archive_id")+" = ? AND "+d.QuoteIdent("flag")+" = ?", arcFlag.ArchiveId, arcFlag.Flag).FirstOrCreate(&arcFlag)
				}
			}
			// 移除字段
			_ = db.Migrator().DropColumn(&model.Archive{}, "flag")
		}
		// end 升级转换部分

		setting := model.Setting{
			Key:   LastRunVersionKey,
			Value: config.Version,
		}

		return db.Save(&setting).Error
	}

	return nil
}

var (
	duplicateKeyNameRe = regexp.MustCompile(`Duplicate key name '([^']+)'`)
	// PostgreSQL 42P07: relation "uni_xxx" already exists.
	duplicatePGIndexNameRe = regexp.MustCompile(`relation "([^"]+)" already exists`)
)

// duplicateKeyName 从 MySQL 1061 报错里取出索引名；不是 1061 返回空串。
// 正则语义保持不变（R1）。
func duplicateKeyName(err error) string {
	if err == nil {
		return ""
	}
	m := duplicateKeyNameRe.FindStringSubmatch(err.Error())
	if len(m) != 2 {
		return ""
	}
	return m[1]
}

// duplicateIndexName 提取「重复索引」报错里的索引名：
//   - MySQL: 仍走 duplicateKeyName（1061 原文正则，行为逐字不变）；
//   - PostgreSQL: 42P07（duplicate_object），索引名在 pgconn.PgError.Message
//     的 relation "<name>" already exists 中；只有 IsDuplicateIndexName 成立
//     时才提取，其它 "already exists" 错误返回空串。
func duplicateIndexName(db *gorm.DB, err error) string {
	if err == nil {
		return ""
	}
	if db == nil {
		return duplicateKeyName(err)
	}
	d := dialect.Of(db)
	if d.Kind() != dialect.Postgres {
		return duplicateKeyName(err)
	}
	if !d.IsDuplicateIndexName(err) {
		return ""
	}
	msg := err.Error()
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Message != "" {
		msg = pgErr.Message
	}
	m := duplicatePGIndexNameRe.FindStringSubmatch(msg)
	if len(m) != 2 {
		return ""
	}
	return m[1]
}

// expectedUniqueColumnForName 判断报错里的索引名是否为某模型 unique 字段的期望约束名
// （gorm 命名策略：uni_<表名>_<列名>）。纯计算，不查库，便于反向对照测试。
func expectedUniqueColumnForName(namer schema.Namer, models []interface{}, name string) (interface{}, string, bool) {
	if name == "" {
		return nil, "", false
	}
	var cache sync.Map
	for _, m := range models {
		s, err := schema.ParseWithSpecialTableName(m, &cache, namer, "")
		if err != nil || s == nil {
			continue
		}
		for _, f := range s.Fields {
			if !f.Unique || f.PrimaryKey {
				continue
			}
			if namer.UniqueName(s.Table, f.DBName) == name {
				return m, f.DBName, true
			}
		}
	}
	return nil, "", false
}

// isBenignDuplicateUniqueIndex 判断 AutoMigrate 抛出的 1061 是否只是「目标唯一索引已存在」。
//
// gorm.io/driver/mysql v1.6.0 的 MigrateColumnUnique 在
// information_schema.columns.COLUMN_KEY 不报 UNI 时会走没有 HasConstraint 保护的分支，
// 直接 ADD CONSTRAINT。多站点并发迁移或元数据滞后时，同名索引可能已被另一连接建好，
// 这时报 1061 但目标其实已达成。放行前必须同时确认：名字是某个 unique 字段的期望约束名，
// 且库里该索引确实唯一、且只覆盖该列 —— 避免把真正的索引冲突误吞掉。
func isBenignDuplicateUniqueIndex(db *gorm.DB, models []interface{}, err error) bool {
	if db == nil {
		return false
	}
	name := duplicateIndexName(db, err)
	if name == "" {
		return false
	}
	m, column, ok := expectedUniqueColumnForName(db.NamingStrategy, models, name)
	if !ok {
		return false
	}
	indexes, ierr := db.Migrator().GetIndexes(m)
	if ierr != nil {
		return false
	}
	for _, idx := range indexes {
		if idx.Name() != name {
			continue
		}
		unique, ok := idx.Unique()
		if !ok || !unique {
			return false
		}
		cols := idx.Columns()
		return len(cols) == 1 && cols[0] == column
	}
	return false
}

func (w *Website) InitModelData() {
	// 表结构（补表/补列/改列宽/索引）完全交给 AutoMigrateDB：版本升级或后台
	// “更新数据库表结构”时都会触发 gorm AutoMigrate。这里只做数据初始化与回填，
	// 不再重复维护一套幂等 DDL（ensure* 家族）。
	d := dialect.Of(w.DB)
	w.ensureConversionClickIdColumns()
	_ = w.backfillModuleKind()
	// 区域库种子与坐标回填是数据初始化；建表/补列由 AutoMigrateDB 负责。
	if w.DB != nil && w.DB.Migrator().HasTable(&model.GeoRegion{}) {
		if _, err := w.ImportRegionSeeds(); err != nil {
			log.Printf("导入区域种子失败（不影响启动）：%v", err)
		} else if _, err := w.BackfillRegionSeedCoordinates(); err != nil {
			log.Printf("回填区域坐标失败（不影响启动）：%v", err)
		}
	}
	// 商品属性拆表的数据回填与旧列清理（3.7.1 回填 + 3.8.0 删列），
	// 顺序与失败闸门见 initArchiveSchema；同时注册查询后补全侧表属性的回调。
	w.initArchiveSchema()
	// 检查默认模型，如果没有，则添加, 默认的模型：1 文章，2 产品
	var modules = []model.Module{
		{
			Id:        1,
			TableName: "article",
			Kind:      model.ModuleKindArticle,
			UrlToken:  "news",
			Name:      w.Tr("articleModule"),
			Title:     w.Tr("ArticleCenter"),
			Fields:    defaultGeoSystemFields(),
			IsSystem:  1,
			Status:    1,
		},
		{
			Id:        2,
			TableName: "product",
			Kind:      model.ModuleKindProduct,
			UrlToken:  "product",
			Name:      w.Tr("productModule"),
			Title:     w.Tr("ProductCenter"),
			Fields:    defaultGeoSystemFields(),
			IsSystem:  1,
			Status:    1,
		},
	}
	for _, m := range modules {
		m.Database = w.Mysql.Database
		var dbModule model.Module
		w.DB.Model(&model.Module{}).Where(d.QuoteIdent("id")+" = ?", m.Id).Take(&dbModule)
		if dbModule.Id == 0 {
			w.DB.Create(&m)
			// 并生成表
			tplPath := fmt.Sprintf("%s/%s", w.GetTemplateDir(), m.TableName)
			m.Migrate(w.DB, tplPath, false)
		} else if dbModule.Name == "" {
			// 修复name
			w.DB.Model(&dbModule).UpdateColumn("name", m.Name)
		}
	}
	// 表字段重新检查
	w.DB.Model(&model.Module{}).Find(&modules)
	for _, m := range modules {
		m.Database = w.Mysql.Database
		tplPath := fmt.Sprintf("%s/%s", w.GetTemplateDir(), m.TableName)
		m.Migrate(w.DB, tplPath, false)
	}
	// 检查导航类别
	navType := model.NavType{Title: w.Tr("DefaultNavigation")}
	navType.Id = 1
	w.DB.Model(&model.NavType{}).FirstOrCreate(&navType)
	// 默认管理员
	_ = w.InitAdmin("admin", "123456", false)
	// 检查分组
	adminGroup := model.AdminGroup{
		Id:          1,
		Title:       w.Tr("SuperAdministrator"),
		Description: w.Tr("SuperAdministratorGroup"),
		Status:      1,
		Setting:     model.GroupSetting{},
	}
	w.DB.Where(d.QuoteIdent("id") + " = 1").FirstOrCreate(&adminGroup)
	// user table
	w.MigrateUserTable(w.PluginUser.Fields, false)
	// set default user groups
	userGroups := []model.UserGroup{
		{

			Title:  w.Tr("OrdinaryUser"),
			Level:  0,
			Status: 1,
		},
		{
			Id:     2,
			Title:  w.Tr("IntermediateUser"),
			Level:  1,
			Status: 1,
		},
		{
			Id:     3,
			Title:  w.Tr("AdvancedUser"),
			Level:  2,
			Status: 1,
		},
	}
	// check if groups not exist
	var groupNum int64
	w.DB.Model(&model.UserGroup{}).Count(&groupNum)
	if groupNum == 0 {
		w.DB.CreateInBatches(userGroups, 10)
	}
	// 升级多分类
	upgradeTime := w.GetSettingValue("upgrade_archive_category")
	if len(upgradeTime) == 0 {
		// 没升级
		go func() {
			defer func() {
				_ = w.SaveSettingValue("upgrade_archive_category", time.Now().Format("2006-01-02 15:04:05"))
			}()
			w.UpgradeMultiCategory()
		}()
	}
	// PostgreSQL：上面的种子数据带显式 ID（站点 1、管理员 1、模块 1/2、导航分类 1、
	// 管理员分组 1、用户分组 2/3），而 serial 序列不会因显式 ID 自动前移。不同步的话
	// 安装/建站完成后第一次自增插入就会撞主键（实测第二个站点报 websites_pkey 23505，
	// 新增管理员报 admins_pkey 23505）。
	// 只同步这几张种子表，避免每次启动对全部序列逐个 setval。
	if w.DB != nil && dialect.Of(w.DB).Kind() == dialect.Postgres {
		if err := dialect.SyncSerialSequencesForTables(w.DB,
			"websites", "admins", "modules", "nav_types", "admin_groups", "user_groups"); err != nil {
			log.Printf("同步 PostgreSQL 自增序列失败：%v", err)
		}
	}
}

// ensureSmsSchema 幂等补齐短信相关的表与列，不依赖 config.Version。
//
// 为什么不能只靠 AutoMigrateDB：它只在 last_run_version != config.Version 时执行。
// 已经跑过 3.8.4 的站点升级后不会重新迁移，于是：
//   - sms_codes / sms_logs 不存在 → 发码报 1146；
//   - users.phone_country 不存在 → 注册/查号报 1054；
//
// 两者都会被前台错误出口归约成「短信发送失败」，根因完全不可见。
//
// 每一步失败都只记日志并继续（不能让建表失败把后续加列也跳过），最后返回聚合
// 错误；调用方 InitModelData 与其它 ensure* 一致，选择记日志后继续启动。
func (w *Website) ensureSmsSchema() error {
	if w.DB == nil {
		return nil
	}
	var errs []error

	needMigrate := !w.DB.Migrator().HasTable(&model.SmsCode{}) ||
		!w.DB.Migrator().HasTable(&model.SmsLog{})
	if needMigrate {
		if err := w.DB.Set("gorm:table_options", "DEFAULT CHARSET=utf8mb4").
			AutoMigrate(&model.SmsCode{}, &model.SmsLog{}); err != nil {
			log.Println("创建短信表 sms_codes / sms_logs 失败：", err)
			errs = append(errs, err)
		}
	}

	// 列定义必须与 model.User 的 gorm tag **逐字一致**（varchar(8) / NOT NULL / DEFAULT '86'），
	// 不能在这里另立一套。
	//
	// 为什么不是「默认空串」：模型 tag 是 `type:varchar(8);not null;default:'86'`，
	// 新装站的 AutoMigrateDB 按 tag 建列；这里若写成 varchar(10) DEFAULT ''，
	// 同一张表在「新装」与「老站升级」两条路径上会长出两种形态（宽度与默认值都不同），
	// 之后任何按 COLUMN_TYPE/DEFAULT 判定的逻辑都会二义，且 `sms_user_test.go`
	// 与 `sms_schema_test.go` 会互相打架（2026-11-15 实测踩到）。
	// 空串与 '86' 在业务上等价（normalizePhoneCountry 把两者都归一成 86），
	// 所以「未绑定手机号」不会被误判成 86 号码持有者——回填 86 仍是独立的数据迁移。
	if w.DB.Migrator().HasTable(&model.User{}) &&
		!w.DB.Migrator().HasColumn(&model.User{}, "phone_country") {
		if err := w.DB.Exec(dialect.Q(w.DB, "ALTER TABLE `users` ADD COLUMN `phone_country` varchar(8) NOT NULL DEFAULT '86'")).Error; err != nil {
			log.Println("添加 users.phone_country 列失败：", err)
			errs = append(errs, err)
		}
	}

	// 表/列建好后仍按 information_schema 复核一次（尤其 sms_logs.template_id
	// 必须 ≥ 500，Twilio 模板正文会超过历史 varchar(64)）。该函数内部已记日志。
	if err := w.ensureSmsLogTemplateColumn(); err != nil {
		errs = append(errs, err)
	}

	return errors.Join(errs...)
}

// ensureSmsLogTemplateColumn 把 sms_logs.template_id 从历史 varchar(64)/varchar(500)
// 幂等加宽到 varchar(2000)（R153）。
//
// 为什么不能只靠 AutoMigrateDB：它只在 last_run_version != config.Version 时执行
// （升级才跑），而模型标签已改成 varchar(2000)，老站库的物理列仍可能是 varchar(64)
// 或 varchar(500)。Twilio 的 TemplateId 槽承载整段未渲染文案（provider/sms/resolve.go），
// Body 上限是 1600 字符，varchar(500) 仍会触发 MySQL 1406 Data too long，整条发码
// 链路直接失败。
//
// 只在 information_schema 报的列宽 < 2000 时执行 ALTER；失败只记日志不 panic；
// 绝不 DROP 列、绝不改数据。
func (w *Website) ensureSmsLogTemplateColumn() error {
	if w.DB == nil || !w.DB.Migrator().HasTable(&model.SmsLog{}) {
		return nil
	}
	d := dialect.Of(w.DB)
	length, err := d.ColumnLength(w.DB, "sms_logs", "template_id")
	if err != nil {
		log.Println("检查 sms_logs.template_id 列宽失败：", err)
		return err
	}
	if length >= 2000 {
		return nil
	}
	var alterErr error
	if d.Kind() == dialect.Postgres {
		alterErr = w.DB.Exec("ALTER TABLE " + d.QuoteIdent("sms_logs") + " ALTER COLUMN " +
			d.QuoteIdent("template_id") + " TYPE varchar(2000)").Error
	} else {
		alterErr = w.DB.Exec(dialect.Q(w.DB, "ALTER TABLE `sms_logs` MODIFY COLUMN `template_id` varchar(2000) NOT NULL DEFAULT ''")).Error
	}
	if alterErr != nil {
		log.Println("加宽 sms_logs.template_id 失败：", alterErr)
		return alterErr
	}
	log.Printf("sms_logs.template_id 列宽已从 %d 加宽到 2000\n", length)
	return nil
}

// ensureStatisticSpiderColumn 把 statistic_logs.spider_count 从 varchar(250) 幂等加宽到 1000。
// AutoMigrateDB 只在 lastVersion != Version 时跑，已升级过的站点不会自动改列宽；
// 不这里补一次，新增 AI 蜘蛛后 JSON 超长会直接写不进统计行。
func (w *Website) ensureStatisticSpiderColumn() error {
	if w.DB == nil || !w.DB.Migrator().HasTable(&model.StatisticLog{}) {
		return nil
	}
	d := dialect.Of(w.DB)
	length, err := d.ColumnLength(w.DB, "statistic_logs", "spider_count")
	if err != nil {
		log.Println("检查 statistic_logs.spider_count 列宽失败：", err)
		return err
	}
	if length >= 1000 {
		return nil
	}
	var alterErr error
	if d.Kind() == dialect.Postgres {
		alterErr = w.DB.Exec("ALTER TABLE " + d.QuoteIdent("statistic_logs") + " ALTER COLUMN " +
			d.QuoteIdent("spider_count") + " TYPE varchar(1000)").Error
	} else {
		alterErr = w.DB.Exec(dialect.Q(w.DB, "ALTER TABLE `statistic_logs` MODIFY COLUMN `spider_count` varchar(1000) default null")).Error
	}
	if alterErr != nil {
		log.Println("加宽 statistic_logs.spider_count 失败：", alterErr)
		return alterErr
	}
	log.Printf("statistic_logs.spider_count 列宽已从 %d 加宽到 1000\n", length)
	return nil
}

// ensureCommentRatingColumn 幂等补 comments.rating 列（1-5，0=未评分）。
// 结构化数据的评分改为只取真实评价分，缺这一列会让评价写入报 1054。
func (w *Website) ensureCommentRatingColumn() error {
	if w.DB == nil || !w.DB.Migrator().HasTable(&model.Comment{}) {
		return nil
	}
	exists, err := dialect.Of(w.DB).ColumnExists(w.DB, "comments", "rating")
	if err != nil {
		log.Println("检查 comments.rating 列失败：", err)
		return err
	}
	if exists {
		return nil
	}
	if err := w.DB.Exec(dialect.Q(w.DB, "ALTER TABLE `comments` ADD COLUMN `rating` tinyint(3) unsigned not null default 0")).Error; err != nil {
		log.Println("添加 comments.rating 列失败：", err)
		return err
	}
	log.Println("comments.rating 列已补齐")
	return nil
}

// ensureUserJobTitleColumn 幂等补 users.job_title 列（作者职务）。
//
// 结构化数据的 author.jobTitle 优先取真实用户，取不到才回落全站
// PluginJsonLdConfig.AuthorJobTitle。缺列时用户写入会报 1054。
func (w *Website) ensureUserJobTitleColumn() error {
	if w.DB == nil || !w.DB.Migrator().HasTable(&model.User{}) {
		return nil
	}
	exists, err := dialect.Of(w.DB).ColumnExists(w.DB, "users", "job_title")
	if err != nil {
		log.Println("检查 users.job_title 列失败：", err)
		return err
	}
	if exists {
		return nil
	}
	if err := w.DB.Exec(dialect.Q(w.DB, "ALTER TABLE `users` ADD COLUMN `job_title` varchar(64) not null default ''")).Error; err != nil {
		log.Println("添加 users.job_title 列失败：", err)
		return err
	}
	log.Println("users.job_title 列已补齐")
	return nil
}

// ensureUserAuthorColumns 幂等补 users.credentials / users.social_profiles 两列。
//
// 与 job_title 同理：AutoMigrateDB 只在 last_run_version != config.Version 时跑，
// 跑过当前版本的老站不会再加列，缺列时保存用户直接报 1054。两列都存「每行一条」
// 的纯文本（资质、社交账号 URL），DDL 与 model.User 的 gorm tag 逐字一致——
// 长度写短了会在写入时被静默截断，读出来就是半条资质。
func (w *Website) ensureUserAuthorColumns() error {
	if w.DB == nil || !w.DB.Migrator().HasTable(&model.User{}) {
		return nil
	}
	columns := []struct {
		name string
		ddl  string
	}{
		{"credentials", dialect.Q(w.DB, "ALTER TABLE `users` ADD COLUMN `credentials` varchar(500) not null default ''")},
		{"social_profiles", dialect.Q(w.DB, "ALTER TABLE `users` ADD COLUMN `social_profiles` varchar(1000) not null default ''")},
	}
	d := dialect.Of(w.DB)
	for _, col := range columns {
		exists, err := d.ColumnExists(w.DB, "users", col.name)
		if err != nil {
			log.Printf("检查 users.%s 列失败：%v", col.name, err)
			return err
		}
		if exists {
			continue
		}
		if err := w.DB.Exec(col.ddl).Error; err != nil {
			log.Printf("添加 users.%s 列失败：%v", col.name, err)
			return err
		}
		log.Printf("users.%s 列已补齐", col.name)
	}
	return nil
}

// ensureUserRemarkColumn 幂等补 users.remark 列（后台管理员备注）。
//
// 与 job_title 同理：AutoMigrateDB 只在 last_run_version != config.Version 时跑，
// 缺列时保存用户直接报 1054。列宽 500 与 model.User.Remark 的 gorm tag 逐字一致。
func (w *Website) ensureUserRemarkColumn() error {
	if w.DB == nil || !w.DB.Migrator().HasTable(&model.User{}) {
		return nil
	}
	exists, err := dialect.Of(w.DB).ColumnExists(w.DB, "users", "remark")
	if err != nil {
		log.Println("检查 users.remark 列失败：", err)
		return err
	}
	if exists {
		return nil
	}
	if err := w.DB.Exec(dialect.Q(w.DB, "ALTER TABLE `users` ADD COLUMN `remark` varchar(500) not null default ''")).Error; err != nil {
		log.Println("添加 users.remark 列失败：", err)
		return err
	}
	log.Println("users.remark 列已补齐")
	return nil
}

// ensureUserIntegralColumn 幂等补 users.integral 列（用户积分，整数）。
//
// 与 remark 同理：AutoMigrateDB 只在 last_run_version != config.Version 时跑，
// 缺列时积分记账会报 1054。列定义与 model.User.Integral 的 gorm tag 逐字一致
// （int(10) / NOT NULL / DEFAULT 0 / COMMENT '用户积分'）。
// 绝不回填、不换算 balance → integral：两者无汇率关系，默认 0 起步。
func (w *Website) ensureUserIntegralColumn() error {
	if w.DB == nil || !w.DB.Migrator().HasTable(&model.User{}) {
		return nil
	}
	exists, err := dialect.Of(w.DB).ColumnExists(w.DB, "users", "integral")
	if err != nil {
		log.Println("检查 users.integral 列失败：", err)
		return err
	}
	if exists {
		return nil
	}
	if err := w.DB.Exec(dialect.Q(w.DB, "ALTER TABLE `users` ADD COLUMN `integral` int(10) NOT NULL DEFAULT 0 COMMENT '用户积分'")).Error; err != nil {
		log.Println("添加 users.integral 列失败：", err)
		return err
	}
	log.Println("users.integral 列已补齐")
	return nil
}

// ensureUserFrozenIntegralColumn 幂等补 users.frozen_integral 列（用户冻结积分）。
//
// 与 integral 同理：AutoMigrateDB 只在 last_run_version != config.Version 时跑，
// 缺列时积分冻结/解冻与可用积分查询会报 1054。列定义与 model.User.FrozenIntegral
// 的 gorm tag 逐字一致（int(10) / NOT NULL / DEFAULT 0 / COMMENT '用户冻结积分'）。
// 默认 0 起步，不回填。
func (w *Website) ensureUserFrozenIntegralColumn() error {
	if w.DB == nil || !w.DB.Migrator().HasTable(&model.User{}) {
		return nil
	}
	exists, err := dialect.Of(w.DB).ColumnExists(w.DB, "users", "frozen_integral")
	if err != nil {
		log.Println("检查 users.frozen_integral 列失败：", err)
		return err
	}
	if exists {
		return nil
	}
	if err := w.DB.Exec(dialect.Q(w.DB, "ALTER TABLE `users` ADD COLUMN `frozen_integral` int(10) NOT NULL DEFAULT 0 COMMENT '用户冻结积分'")).Error; err != nil {
		log.Println("添加 users.frozen_integral 列失败：", err)
		return err
	}
	log.Println("users.frozen_integral 列已补齐")
	return nil
}

// integralLogTableDDL 与 gorm AutoMigrate(&model.IntegralLog{}) 的建表产物逐字一致。
var integralLogTableDDL = dialect.Q(nil, "CREATE TABLE IF NOT EXISTS `integral_logs` ("+
	"`id` int(10) unsigned NOT NULL AUTO_INCREMENT,"+
	"`created_time` int(11) DEFAULT NULL,"+
	"`updated_time` int(11) DEFAULT NULL,"+
	"`user_id` bigint(20) NOT NULL DEFAULT 0,"+
	"`integral` bigint(20) NOT NULL DEFAULT 0,"+
	"`after_integral` bigint(20) NOT NULL DEFAULT 0,"+
	"`frozen_integral` bigint(20) NOT NULL DEFAULT 0,"+
	"`after_frozen_integral` bigint(20) NOT NULL DEFAULT 0,"+
	"`order_id` varchar(32) NOT NULL DEFAULT '',"+
	"`remark` varchar(250) NOT NULL DEFAULT '',"+
	"`status` tinyint(1) NOT NULL DEFAULT 0,"+
	"`type` tinyint(4) NOT NULL DEFAULT 0,"+
	"`task_id` int(10) NOT NULL DEFAULT 0,"+
	"PRIMARY KEY (`id`),"+
	"KEY `idx_integral_logs_user_id_id` (`user_id`,`id`),"+
	"KEY `idx_created_time` (`created_time`),"+
	"KEY `idx_updated_time` (`updated_time`),"+
	"KEY `idx_integral_logs_user_id` (`user_id`),"+
	"KEY `idx_integral_logs_order_id` (`order_id`)"+
	") ENGINE=InnoDB DEFAULT CHARSET=utf8mb4")

// ensureIntegralLogTable 幂等补 integral_logs 表及其索引。
//
// 为什么不能只靠 AutoMigrateDB：它只在 last_run_version != config.Version 时执行。
// 新装站由 AutoMigrateDB 按同一份 DDL 建表；老站（含从 anqicms 迁移来的库）走这里：
//   - 缺表时 CREATE TABLE IF NOT EXISTS 建出与 AutoMigrate 一致的表结构；
//   - 表已存在时不会重建，再按 information_schema.STATISTICS 逐个补齐缺失索引
//     （包含按用户查流水分页用的复合索引 (user_id, id)）。
//
// 失败只记日志并返回聚合错误，由 InitModelData 容错继续启动。
func (w *Website) ensureIntegralLogTable() error {
	if w.DB == nil {
		return nil
	}
	var errs []error
	if !w.DB.Migrator().HasTable(&model.IntegralLog{}) {
		if err := w.DB.Exec(dialect.Q(w.DB, integralLogTableDDL)).Error; err != nil {
			log.Println("创建 integral_logs 表失败：", err)
			errs = append(errs, err)
		} else {
			log.Println("integral_logs 表已补齐")
		}
	}
	// 表已存在（老站/刚建表）时幂等补冻结积分两列：新装站由上面的 DDL 一次建全，
	// 老站缺列会导致积分流水读写报 1054。
	columns := []struct {
		name string
		ddl  string
	}{
		{"frozen_integral", dialect.Q(w.DB, "ALTER TABLE `integral_logs` ADD COLUMN `frozen_integral` bigint(20) NOT NULL DEFAULT 0")},
		{"after_frozen_integral", dialect.Q(w.DB, "ALTER TABLE `integral_logs` ADD COLUMN `after_frozen_integral` bigint(20) NOT NULL DEFAULT 0")},
	}
	d := dialect.Of(w.DB)
	for _, col := range columns {
		exists, err := d.ColumnExists(w.DB, "integral_logs", col.name)
		if err != nil {
			log.Printf("检查 integral_logs.%s 列失败：%v", col.name, err)
			errs = append(errs, err)
			continue
		}
		if exists {
			continue
		}
		if err := w.DB.Exec(col.ddl).Error; err != nil {
			log.Printf("添加 integral_logs.%s 列失败：%v", col.name, err)
			errs = append(errs, err)
			continue
		}
		log.Printf("integral_logs.%s 列已补齐", col.name)
	}
	indexes := []struct {
		name string
		cols string
	}{
		{"idx_integral_logs_user_id_id", dialect.Q(w.DB, "(`user_id`,`id`)")},
		{"idx_created_time", dialect.Q(w.DB, "(`created_time`)")},
		{"idx_updated_time", dialect.Q(w.DB, "(`updated_time`)")},
		{"idx_integral_logs_user_id", dialect.Q(w.DB, "(`user_id`)")},
		{"idx_integral_logs_order_id", dialect.Q(w.DB, "(`order_id`)")},
	}
	for _, idx := range indexes {
		exists, err := d.IndexExists(w.DB, "integral_logs", idx.name)
		if err != nil {
			log.Printf("检查 integral_logs.%s 索引失败：%v", idx.name, err)
			errs = append(errs, err)
			continue
		}
		if exists {
			continue
		}
		if err := w.DB.Exec(dialect.Q(w.DB, "ALTER TABLE `integral_logs` ADD INDEX `"+idx.name+"` "+idx.cols)).Error; err != nil {
			log.Printf("添加 integral_logs.%s 索引失败：%v", idx.name, err)
			errs = append(errs, err)
			continue
		}
		log.Printf("integral_logs.%s 索引已补齐", idx.name)
	}
	if len(errs) > 0 {
		return errors.Join(errs...)
	}
	return nil
}

// ensureOrderIntegralAmountColumn 幂等补 orders.integral_amount 列（积分充值订单到账积分）。
//
// 与 users.integral 同理：AutoMigrateDB 只在版本变化时跑，老站缺列会让订单读写报 1054。
// 列定义与 model.Order.IntegralAmount 的 gorm tag 逐字一致（bigint(20) / NOT NULL / DEFAULT 0）。
func (w *Website) ensureOrderIntegralAmountColumn() error {
	if w.DB == nil || !w.DB.Migrator().HasTable(&model.Order{}) {
		return nil
	}
	exists, err := dialect.Of(w.DB).ColumnExists(w.DB, "orders", "integral_amount")
	if err != nil {
		log.Println("检查 orders.integral_amount 列失败：", err)
		return err
	}
	if exists {
		return nil
	}
	if err := w.DB.Exec(dialect.Q(w.DB, "ALTER TABLE `orders` ADD COLUMN `integral_amount` bigint(20) NOT NULL DEFAULT 0 COMMENT '到账积分'")).Error; err != nil {
		log.Println("添加 orders.integral_amount 列失败：", err)
		return err
	}
	log.Println("orders.integral_amount 列已补齐")
	return nil
}

// ensureUserPhoneVerifiedColumn 幂等补 users.phone_verified 列（手机号是否已验证）。
//
// 老站升级建列时做一次历史回填：本列出现之前系统没有单独记录验证状态，
// 已绑定的手机号绝大多数来自短信登录/注册/换绑（均已验码），按非空视为已验证；
// 之后后台手动改号或新录入的号码由业务代码明确置为未验证。
func (w *Website) ensureUserPhoneVerifiedColumn() error {
	if w.DB == nil || !w.DB.Migrator().HasTable(&model.User{}) {
		return nil
	}
	exists, err := dialect.Of(w.DB).ColumnExists(w.DB, "users", "phone_verified")
	if err != nil {
		log.Println("检查 users.phone_verified 列失败：", err)
		return err
	}
	if exists {
		return nil
	}
	if err := w.DB.Exec(dialect.Q(w.DB, "ALTER TABLE `users` ADD COLUMN `phone_verified` tinyint(1) not null default 0")).Error; err != nil {
		log.Println("添加 users.phone_verified 列失败：", err)
		return err
	}
	// 列刚建好时的一次性回填（仅在新建列分支执行，不会反复覆盖后台改号后的状态）。
	if err := backfillUserPhoneVerified(w.DB); err != nil {
		log.Println("回填 users.phone_verified 失败：", err)
		return err
	}
	log.Println("users.phone_verified 列已补齐")
	return nil
}

// backfillUserPhoneVerified 在 users.phone_verified 刚建出来时做一次性回填：
// 已绑定的手机号绝大多数来自短信登录/注册/换绑（均已验码），按非空视为已验证。
func backfillUserPhoneVerified(db *gorm.DB) error {
	if db == nil || !db.Migrator().HasTable(&model.User{}) ||
		!db.Migrator().HasColumn(&model.User{}, "phone_verified") {
		return nil
	}
	return db.Model(&model.User{}).Where("phone <> ''").UpdateColumn("phone_verified", true).Error
}

// ensureGeoAuditTable 幂等补 geo_audits 表（GEO 就绪度审计报告）。
//
// 只建表不加列：表结构随 check_version 变化的只有 JSON 文本列，
// 加字段时走 AutoMigrateDB，这里不重复维护列清单。
func (w *Website) ensureGeoAuditTable() error {
	if w.DB == nil {
		return nil
	}
	if w.DB.Migrator().HasTable(&model.GeoAudit{}) {
		return nil
	}
	if err := w.DB.Set("gorm:table_options", "DEFAULT CHARSET=utf8mb4").
		AutoMigrate(&model.GeoAudit{}); err != nil {
		log.Println("创建 geo_audits 表失败：", err)
		return err
	}
	log.Println("geo_audits 表已补齐")
	return nil
}

// ensureGeoCrawlDailyTable 幂等补建 AI 抓取日聚合表。
// 不碰 statistic_logs.spider_count：那是固定宽度的「蜘蛛名→次数」JSON，
// 承载不了路径/返回码/字节数，改它只会引入写入失败面。
//
// 老表（B14 之前建的表）没有 place_id 列，唯一索引也只有三列：
// AutoMigrateDB 只在版本变化时重跑，所以升级必须在每次初始化时幂等补齐，
// 否则聚合写入会报 1054/1062。DDL 全部写成完整字面量，不做字符串拼接。
func (w *Website) ensureGeoCrawlDailyTable() error {
	if w.DB == nil {
		return nil
	}
	d := dialect.Of(w.DB)
	if !w.DB.Migrator().HasTable(&model.GeoCrawlDaily{}) {
		if err := w.DB.Set("gorm:table_options", d.TableOptions()).
			AutoMigrate(&model.GeoCrawlDaily{}); err != nil {
			log.Println("创建 geo_crawl_daily 表失败：", err)
			return err
		}
		log.Println("geo_crawl_daily 表已补齐")
		return nil
	}
	const indexName = "idx_geo_crawl_day_vendor_kind"
	hasPlaceID, err := d.ColumnExists(w.DB, "geo_crawl_daily", "place_id")
	if err != nil {
		log.Printf("检查 geo_crawl_daily.place_id 列失败：%v", err)
		return err
	}
	if !hasPlaceID {
		if err := dialect.AddColumnIfMissingMySQL(w.DB, "geo_crawl_daily", "place_id",
			"int(10) unsigned NOT NULL DEFAULT 0"); err != nil {
			log.Printf("添加 geo_crawl_daily.place_id 列失败：%v", err)
			return err
		}
		log.Println("geo_crawl_daily.place_id 列已补齐")
	}
	idxColumns, err := d.IndexColumns(w.DB, "geo_crawl_daily", indexName)
	if err != nil {
		log.Printf("检查 geo_crawl_daily 唯一索引失败：%v", err)
		return err
	}
	for _, column := range idxColumns {
		if column == "place_id" {
			return nil
		}
	}
	if len(idxColumns) > 0 {
		if err := dropIndexForDialect(w.DB, "geo_crawl_daily", indexName); err != nil {
			log.Printf("删除 geo_crawl_daily 旧索引失败：%v", err)
			return err
		}
	}
	if err := addUniqueIndexForDialect(w.DB, "geo_crawl_daily", indexName,
		"statistic_date", "vendor", "kind", "place_id"); err != nil {
		log.Printf("重建 geo_crawl_daily 唯一索引失败：%v", err)
		return err
	}
	log.Println("geo_crawl_daily 唯一索引已纳入 place_id")
	return nil
}

// ensureJsonLdColumns 幂等补自定义 JSON-LD 列。
//
// archives / archive_drafts 共享同一套 ID，各自持有一列：发布/撤回只在两张主表
// 之间搬行，列跟着行走，不需要额外同步。categories 同时承载分类与单页（Type=3）。
// 缺列时读取侧拿到零值（等于没配），不会报错，所以这里必须显式补。
func (w *Website) ensureJsonLdColumns() error {
	if w.DB == nil {
		return nil
	}
	d := dialect.Of(w.DB)
	for _, table := range []string{"archives", "archive_drafts", "categories"} {
		if !w.DB.Migrator().HasTable(table) {
			continue
		}
		exists, err := d.ColumnExists(w.DB, table, "json_ld")
		if err != nil {
			log.Printf("检查 %s.json_ld 列失败：%v", table, err)
			return err
		}
		if exists {
			continue
		}
		if err := w.DB.Exec(dialect.Q(w.DB, fmt.Sprintf("ALTER TABLE `%s` ADD COLUMN `json_ld` text default null", table))).Error; err != nil {
			log.Printf("添加 %s.json_ld 列失败：%v", table, err)
			return err
		}
		log.Printf("%s.json_ld 列已补齐", table)
	}
	return nil
}

// ensureConversionClickIdColumns 幂等放宽未索引的 click_id 列到 varchar(1024)，
// 保证 TikTok ttclid（最长 1000 字符）端到端不截断；stat_identity.click_id 带索引，
// 受 MySQL 5.7 utf8mb4 索引长度上限约束，仍保持 255。
func (w *Website) ensureConversionClickIdColumns() {
	if w == nil || w.DB == nil {
		return
	}
	for _, dst := range []interface{}{&model.StatEvent{}, &model.Guestbook{}, &model.Order{}} {
		cols, err := w.DB.Migrator().ColumnTypes(dst)
		if err != nil {
			continue
		}
		for _, c := range cols {
			if !strings.EqualFold(c.Name(), "click_id") {
				continue
			}
			length, _ := c.Length()
			if length >= 1024 || length <= 0 {
				break
			}
			if err := w.DB.Migrator().AlterColumn(dst, "ClickId"); err != nil {
				log.Printf("放宽 click_id 列宽失败：%v", err)
			}
			break
		}
	}
}

func getColumns(db *gorm.DB, dst interface{}) ([]string, error) {
	columnsTypes, err := db.Migrator().ColumnTypes(dst)
	if err != nil {
		return nil, err
	}

	var columns []string
	for _, column := range columnsTypes {
		columns = append(columns, column.Name())
	}

	return columns, nil
}

// joinQuotedIdents renders a column list for the dialect's identifier quote
// character. On MySQL it reproduces the historical backtick-quoted,
// comma-joined spelling exactly (including the empty-list case), so MySQL SQL
// stays byte-for-byte identical (R1).
func joinQuotedIdents(d dialect.Dialect, names []string) string {
	if len(names) == 0 {
		return d.QuoteIdent("")
	}
	quoted := make([]string, len(names))
	for i, name := range names {
		quoted[i] = d.QuoteIdent(name)
	}
	return strings.Join(quoted, ",")
}

// dropIndexForDialect drops an index. MySQL keeps the historical
// "ALTER TABLE `t` DROP INDEX `i`" statement byte-for-byte (R1); PostgreSQL
// uses DROP INDEX IF EXISTS through the dialect helper.
func dropIndexForDialect(db *gorm.DB, table, index string) error {
	d := dialect.Of(db)
	if d.Kind() == dialect.Postgres {
		return dialect.DropIndex(db, table, index)
	}
	return db.Exec("ALTER TABLE " + d.QuoteIdent(table) + " DROP INDEX " + d.QuoteIdent(index)).Error
}

// addUniqueIndexForDialect creates a unique index. MySQL keeps the historical
// "ALTER TABLE `t` ADD UNIQUE INDEX ..." statement byte-for-byte (R1);
// PostgreSQL uses CREATE UNIQUE INDEX IF NOT EXISTS through the dialect helper.
func addUniqueIndexForDialect(db *gorm.DB, table, index string, columns ...string) error {
	d := dialect.Of(db)
	if d.Kind() == dialect.Postgres {
		return dialect.AddIndexIfMissing(db, table, index, true, columns...)
	}
	quoted := make([]string, len(columns))
	for i, column := range columns {
		quoted[i] = d.QuoteIdent(column)
	}
	return db.Exec("ALTER TABLE " + d.QuoteIdent(table) + " ADD UNIQUE INDEX " +
		d.QuoteIdent(index) + " (" + strings.Join(quoted, ", ") + ")").Error
}

// forceChangeArchiveTitle
// 强制修改标题，使其符合mysql 5.6的190长度
func forceChangeArchiveTitle(db *gorm.DB) {
	// PostgreSQL 的 varchar 没有 MySQL 5.6 的 190 字符索引长度限制，无需截断。
	if dialect.Of(db).Kind() == dialect.Postgres {
		return
	}
	columnsTypes, err := db.Migrator().ColumnTypes(&model.Archive{})
	if err != nil {
		return
	}

	for _, column := range columnsTypes {
		if column.Name() == "title" {
			if colLen, _ := column.Length(); colLen > 190 {
				// 修改title的长度
				db.Exec(dialect.Q(db, "UPDATE `archives` SET `title` = LEFT(`title`, 190) WHERE CHAR_LENGTH(`title`) > 190"))
			}
			break
		}
	}
}

// migrationModels 是 AutoMigrateDB 的唯一模型清单；PG 索引名规范化
// 也要读同一份清单，避免两处名单漂移。
func migrationModels() []interface{} {
	return []interface{}{
		&model.Admin{},
		&model.AdminGroup{},
		&model.AdminLoginLog{},
		&model.AdminLog{},
		&model.Attachment{},
		&model.AttachmentFolder{},
		&model.VideoTask{},
		&model.Category{},
		&model.Nav{},
		&model.NavType{},
		&model.Link{},
		&model.Comment{},
		&model.CommentPraise{},
		&model.Anchor{},
		&model.AnchorData{},
		&model.Guestbook{},
		&model.Keyword{},
		&model.Material{},
		&model.MaterialCategory{},
		&model.MaterialData{},
		&model.StatisticLog{},
		&model.StatEvent{},
		&model.StatDaily{},
		&model.StatPageDaily{},
		&model.StatRefDaily{},
		&model.StatCampaignDaily{},
		&model.StatDeviceDaily{},
		&model.StatGeoDaily{},
		&model.StatEventDaily{},
		&model.StatGoal{},
		&model.StatGoalDaily{},
		&model.StatIdentity{},
		&model.ConversionTouch{},
		&model.ConversionAttribution{},
		&model.ConversionPostback{},
		&model.ConversionConsent{},
		&model.Tag{},
		&model.TagData{},
		&model.Redirect{},
		&model.Module{},
		&model.ArchiveData{},
		&model.SpiderInclude{},
		&model.Setting{},
		&model.Website{},
		&model.AiArticlePlan{},
		&model.ArchiveCategory{},
		&model.ArchiveRelation{},
		&model.ArchiveFlag{},
		&model.HtmlPushLog{},
		&model.Archive{},
		&model.ArchiveProduct{},
		&model.ArchiveDraft{},
		&model.TranslateLog{},
		&model.TranslateHtmlLog{},
		&model.TranslateTextLog{},

		&model.User{},
		&model.UserGroup{},
		&model.UserGroupCategory{},
		&model.LoginLog{},
		&model.UserWechat{},
		&model.UserWithdraw{},
		&model.WeappQrcode{},
		&model.SubscribedUser{},
		&model.Order{},
		&model.OrderDetail{},
		&model.OrderAddress{},
		&model.OrderRefund{},
		&model.OrderAftersales{},
		&model.Payment{},
		&model.Finance{},
		// 用户积分流水（users.integral 与之配套）
		&model.IntegralLog{},
		&model.Commission{},
		&model.WechatMenu{},
		&model.WechatMessage{},
		&model.WechatReplyRule{},
		&model.TagContent{},
		&model.ExchangeRate{},
		&model.ExchangeRateHistory{},
		&model.ArchiveOption{},
		&model.ArchiveOptionValue{},
		&model.ArchiveSku{},
		&model.Coupon{},
		&model.CouponCode{},
		&model.CouponArchive{},
		&model.Subscriber{},
		&model.SubscriberCategory{},
		&model.Wishlist{},
		&model.OrderReview{},
		&model.OrderReviewPraise{},
		&model.ArchiveFavorite{},
		&model.AiChatMessage{},
		&model.AiAgent{},
		&model.AiAgentLog{},
		&model.AiAgentCheckpoint{},
		&model.AiUsageLog{},
		&model.AiMcpAuditLog{},
		&model.Place{},
		&model.GeoRegion{},
		&model.GeoAudit{},
		&model.GeoCrawlDaily{},
		&model.GeoBusiness{},
		&model.GeoQuestion{},
		&model.GeoAnswerSample{},
		&model.GeoCitation{},
		&model.GeoSourceAsset{},
		&model.GeoSourceQuestion{},
		&model.GeoActionItem{},
		&model.PlaceGenTask{},
		&model.PlacePublishTask{},
		&model.Cart{},
		&model.SearchLog{},
		&model.WholesaleRule{},
		&model.CommunicationOrder{},
		&model.CommunicationMessage{},
		&model.Activity{},
		&model.ActivitySku{},
		&model.OrderService{},
		&model.OrderServiceAddon{},
		&model.ProductSyncStatus{},
		&model.ProductSyncLog{},
		&model.PaymentAccount{},
		&model.PaymentStatistic{},
		&model.MailPlan{},
		&model.OrderOptionStock{},
		// 站点智能体接入飞书/钉钉：渠道、绑定、目标、入站、会话、租约、审计
		&model.MessageChannel{},
		&model.ChannelBindingToken{},
		&model.ChannelBinding{},
		&model.ChannelTarget{},
		&model.ChannelInbox{},
		&model.ChannelSession{},
		&model.ChannelLease{},
		&model.ChannelAudit{},
		// 通知事件、规则、模板与逐目标投递
		&model.NotificationRule{},
		&model.NotificationTemplate{},
		&model.NotificationEvent{},
		&model.NotificationDelivery{},
		// 短信验证码状态机与发送流水
		&model.SmsCode{},
		&model.SmsLog{},
	}
}
