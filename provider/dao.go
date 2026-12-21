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
	open := func(database string) (*gorm.DB, error) {
		base := postgres.New(postgres.Config{
			DSN:                  postgresDSN(cfg, database),
			PreferSimpleProtocol: true,
		})
		pgBase, ok := base.(*postgres.Dialector)
		if !ok {
			return nil, fmt.Errorf("unexpected PostgreSQL dialector type %T", base)
		}
		return gorm.Open(pgDialector{Dialector: *pgBase}, gormCfg)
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
	// 连接池设置 — 优先通过数据库服务端系统变量自动配置
	maxConns := 1000
	maxIdle := 500
	connMaxLifetime := 5 * time.Minute
	connMaxIdleTime := 30 * time.Second

	var maxConnections int
	row := sqlDB.QueryRow("SHOW VARIABLES LIKE 'max_connections'")
	if err := row.Scan(new(string), &maxConnections); err == nil && maxConnections > 0 {
		maxConns = int(float64(maxConnections) * 0.8)
		if maxConns < 20 {
			maxConns = 20
		}
		maxIdle = maxConns / 2
		if maxIdle < 20 {
			maxIdle = 20
		}
	}

	var waitTimeout int
	row = sqlDB.QueryRow("SHOW VARIABLES LIKE 'wait_timeout'")
	if err := row.Scan(new(string), &waitTimeout); err == nil && waitTimeout > 10 {
		connMaxLifetime = time.Duration(waitTimeout*8/10) * time.Second
	}

	sqlDB.SetMaxIdleConns(maxIdle)
	sqlDB.SetMaxOpenConns(maxConns)
	sqlDB.SetConnMaxLifetime(connMaxLifetime)
	sqlDB.SetConnMaxIdleTime(connMaxIdleTime)
	err = db.Use(&model.NextArchiveIdPlugin{})
	if err != nil {
		return nil, err
	}
	return db, nil
}

func AutoMigrateDB(db *gorm.DB, force bool) error {
	if !force {
		var lastVersion string
		db.Model(&model.Setting{}).Where("`key` = ?", LastRunVersionKey).Pluck("value", &lastVersion)
		if lastVersion != config.Version {
			force = true
		}
	}
	if force {
		// 强制转换archive表的title字段
		forceChangeArchiveTitle(db)

		// 自动迁移数据库
		var models = []interface{}{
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
			&model.GeoBusiness{},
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
		//自动迁移数据库
		// MySQL's TableOptions() is exactly "DEFAULT CHARSET=utf8mb4"; PostgreSQL returns "".
		err := db.Set("gorm:table_options", dialect.Of(db).TableOptions()).AutoMigrate(models...)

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
		// 循环所有表，逐个删除 deleted_at
		for _, table := range models {
			// 检查表是否有 deleted_at 列
			if db.Migrator().HasColumn(table, "deleted_at") {
				db.Unscoped().Where("`deleted_at` is not null").Delete(table)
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
			columnString := "`" + strings.Join(columns, "`,`") + "`"
			db.Exec("INSERT INTO `archive_drafts` (?) SELECT ? FROM `archives` WHERE `status` != 1", gorm.Expr(columnString), gorm.Expr(columnString))
			db.Where("`status` != 1").Delete(model.Archive{})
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
					db.Model(&model.ArchiveFlag{}).Where("`archive_id` = ? AND `flag` = ?", arcFlag.ArchiveId, arcFlag.Flag).FirstOrCreate(&arcFlag)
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

var duplicateKeyNameRe = regexp.MustCompile(`Duplicate key name '([^']+)'`)

// duplicateKeyName 从 MySQL 1061 报错里取出索引名；不是 1061 返回空串。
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
	name := duplicateKeyName(err)
	if name == "" || db == nil {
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
	// 老站库的 modules 表没有 kind 列，Automigrate 又只在版本变化时跑，
	// 所以这里无条件补一次（幂等）。
	_ = w.ensureModuleKindColumn()
	// 用户组-可投稿栏目关系表：同样不能只靠 AutoMigrateDB（见 ensureUserGroupCategoryTable）。
	_ = w.ensureUserGroupCategoryTable()
	// PayPal 退款字段（payments.capture_id / order_refunds.terrace_id）：退款链路缺列直接报错。
	_ = w.ensurePaypalColumns()
	// sms_logs.template_id 历史列宽只有 varchar(64)，而 Twilio 的该槽承载整段
	// 未渲染文案（英文文案普遍 > 64 字符），老库必须幂等加宽（R138）。
	_ = w.ensureSmsLogTemplateColumn()
	// statistic_logs.spider_count 历史列宽 varchar(250)：AI 蜘蛛纳入默认识别后
	// 蜘蛛种类翻倍，JSON 会超长导致统计写入失败，老库必须幂等加宽。
	_ = w.ensureStatisticSpiderColumn()
	// comments.rating 是评价评分字段（1-5，0=未评分）。老库没有这一列，
	// 而 AutoMigrateDB 只在版本变化时跑，必须在这里幂等补一次。
	_ = w.ensureCommentRatingColumn()
	// users.job_title 是结构化数据的作者职务。老库没有这一列，而 AutoMigrateDB
	// 只在版本变化时跑，必须在这里幂等补一次，否则作者资质永远读不到。
	_ = w.ensureUserJobTitleColumn()
	// users.credentials / social_profiles 是作者资质与社交账号（结构化数据
	// author.hasCredential / author.sameAs）。同上，老库必须在这里幂等补。
	_ = w.ensureUserAuthorColumns()
	// users.remark 是后台管理员给用户的备注。同样不能只靠 AutoMigrateDB，
	// 老站跑过当前版本后不会再迁移，缺列时后台保存用户会报 1054。
	_ = w.ensureUserRemarkColumn()
	// users.integral 是用户积分（整数积分）。老站跑过当前版本后不会再迁移，
	// 缺列时积分记账会报 1054；只补列，不回填也不换算 balance。
	_ = w.ensureUserIntegralColumn()
	// users.frozen_integral 是用户冻结积分（不可消费部分，可用积分 = integral - frozen_integral）。
	// 同上：老站跑过当前版本后不会再迁移，缺列时冻结/解冻与可用积分查询会报 1054。
	_ = w.ensureUserFrozenIntegralColumn()
	// integral_logs 是用户积分流水表（含 (user_id, id) 复合索引）。
	// 新装站走 AutoMigrateDB，老站必须在这里幂等补表与索引。
	_ = w.ensureIntegralLogTable()
	// orders.integral_amount 是积分充值订单的到账积分数。老站跑过当前版本后
	// AutoMigrateDB 不会再跑，缺列时积分充值订单读写会报 1054。
	_ = w.ensureOrderIntegralAmountColumn()
	// users.phone_verified 记录手机号是否经过短信验证码验证（后台用户管理展示）。
	// 同上：老站跑过当前版本后不会再自动迁移，必须在这里幂等补列。
	_ = w.ensureUserPhoneVerifiedColumn()
	// geo_audits 是 GEO 就绪度审计的不可变报告表。新装站走 AutoMigrateDB，
	// 老站跑过当前版本后不会再迁移，必须在初始化时幂等补一次。
	_ = w.ensureGeoAuditTable()
	// 区域库（geo_regions）与业务线（geo_businesses）是城市区县分站的基础表。
	// 同上：新装站走 AutoMigrateDB，老站必须在这里幂等补表并导入内置种子。
	if err := w.ensureGeoRegionTables(); err != nil {
		log.Printf("补建区域库表失败（不影响启动）：%v", err)
	} else if _, err := w.ImportRegionSeeds(); err != nil {
		log.Printf("导入区域种子失败（不影响启动）：%v", err)
	} else if _, err := w.BackfillRegionSeedCoordinates(); err != nil {
		log.Printf("回填区域坐标失败（不影响启动）：%v", err)
	}
	// places 的站群字段（biz_id/region_id/level/theme/content_version 等）：
	// AutoMigrateDB 只在版本变化时跑，老库必须在这里幂等补列。
	if err := w.ensurePlaceColumns(); err != nil {
		log.Printf("补建城市站站群字段失败（不影响启动）：%v", err)
	}
	// place_gen_tasks 是批量建站/删站的任务进度表。
	// 同上：老站跑过当前版本后不会再迁移，缺表会让进度端点直接报 1146。
	if err := w.ensurePlaceGenTaskTable(); err != nil {
		log.Printf("补建批量建站任务表失败（不影响启动）：%v", err)
	}
	// place_publish_tasks 是内容工厂定量发布任务表（R-810）。
	if err := w.ensurePlacePublishTaskTable(); err != nil {
		log.Printf("补建定量发布任务表失败（不影响启动）：%v", err)
	}
	// ai_article_plans.place_id 与唯一键 (type, keyword, place_id)（R-801）。
	if err := w.ensureAiArticlePlanPlaceColumn(); err != nil {
		log.Printf("补建写作计划 place 维度失败（不影响启动）：%v", err)
	}
	// json_ld 是自定义 JSON-LD（archives / archive_drafts / categories 三张表）。
	// 同样不能只靠 AutoMigrateDB：跑过当前版本的站点不会再迁移。
	_ = w.ensureJsonLdColumns()
	// 旧站升级不会建出 sms_codes / sms_logs / users.phone_country：
	// AutoMigrateDB 只在 last_run_version != config.Version 时跑，跑过 3.8.4 的
	// 站点不会再迁移。缺表发码报 1146、缺列注册报 1054，且会被错误出口归约成
	// 「短信发送失败」而看不出根因。这里每次初始化都幂等补一次。
	_ = w.ensureSmsSchema()
	// 商品属性拆表（3.7.1 回填 + 3.8.0 删列），顺序与失败闸门见 initArchiveSchema。
	w.initArchiveSchema()
	// 翻译文本缓存的 md5 必须是唯一索引：AI 引擎下一个页面 90 个 goroutine
	// 会并发 FirstOrCreate 同一段文本，没有唯一约束就会插入重复行。
	if err := w.ensureTranslateTextUniqueIndex(); err != nil {
		log.Printf("补建翻译缓存唯一索引失败（不影响启动）：%v", err)
	}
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
		w.DB.Model(&model.Module{}).Where("`id` = ?", m.Id).Take(&dbModule)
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
	w.DB.Where("`id` = 1").FirstOrCreate(&adminGroup)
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
		if err := w.DB.Exec("ALTER TABLE `users` ADD COLUMN `phone_country` varchar(8) NOT NULL DEFAULT '86'").Error; err != nil {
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
	var length int64
	if err := w.DB.Raw(
		"SELECT COALESCE(CHARACTER_MAXIMUM_LENGTH, 0) FROM information_schema.COLUMNS " +
			"WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = 'sms_logs' AND COLUMN_NAME = 'template_id'").
		Row().Scan(&length); err != nil {
		log.Println("检查 sms_logs.template_id 列宽失败：", err)
		return err
	}
	if length >= 2000 {
		return nil
	}
	if err := w.DB.Exec("ALTER TABLE `sms_logs` MODIFY COLUMN `template_id` varchar(2000) NOT NULL DEFAULT ''").Error; err != nil {
		log.Println("加宽 sms_logs.template_id 失败：", err)
		return err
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
	var length int64
	if err := w.DB.Raw(
		"SELECT COALESCE(CHARACTER_MAXIMUM_LENGTH, 0) FROM information_schema.COLUMNS " +
			"WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = 'statistic_logs' AND COLUMN_NAME = 'spider_count'").
		Row().Scan(&length); err != nil {
		log.Println("检查 statistic_logs.spider_count 列宽失败：", err)
		return err
	}
	if length >= 1000 {
		return nil
	}
	if err := w.DB.Exec("ALTER TABLE `statistic_logs` MODIFY COLUMN `spider_count` varchar(1000) default null").Error; err != nil {
		log.Println("加宽 statistic_logs.spider_count 失败：", err)
		return err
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
	var count int64
	if err := w.DB.Raw(
		"SELECT COUNT(*) FROM information_schema.COLUMNS " +
			"WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = 'comments' AND COLUMN_NAME = 'rating'").
		Row().Scan(&count); err != nil {
		log.Println("检查 comments.rating 列失败：", err)
		return err
	}
	if count > 0 {
		return nil
	}
	if err := w.DB.Exec("ALTER TABLE `comments` ADD COLUMN `rating` tinyint(3) unsigned not null default 0").Error; err != nil {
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
	var count int64
	if err := w.DB.Raw(
		"SELECT COUNT(*) FROM information_schema.COLUMNS " +
			"WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = 'users' AND COLUMN_NAME = 'job_title'").
		Row().Scan(&count); err != nil {
		log.Println("检查 users.job_title 列失败：", err)
		return err
	}
	if count > 0 {
		return nil
	}
	if err := w.DB.Exec("ALTER TABLE `users` ADD COLUMN `job_title` varchar(64) not null default ''").Error; err != nil {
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
		{"credentials", "ALTER TABLE `users` ADD COLUMN `credentials` varchar(500) not null default ''"},
		{"social_profiles", "ALTER TABLE `users` ADD COLUMN `social_profiles` varchar(1000) not null default ''"},
	}
	for _, col := range columns {
		var count int64
		if err := w.DB.Raw(
			"SELECT COUNT(*) FROM information_schema.COLUMNS "+
				"WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = 'users' AND COLUMN_NAME = ?", col.name).
			Row().Scan(&count); err != nil {
			log.Printf("检查 users.%s 列失败：%v", col.name, err)
			return err
		}
		if count > 0 {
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
	var count int64
	if err := w.DB.Raw(
		"SELECT COUNT(*) FROM information_schema.COLUMNS " +
			"WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = 'users' AND COLUMN_NAME = 'remark'").
		Row().Scan(&count); err != nil {
		log.Println("检查 users.remark 列失败：", err)
		return err
	}
	if count > 0 {
		return nil
	}
	if err := w.DB.Exec("ALTER TABLE `users` ADD COLUMN `remark` varchar(500) not null default ''").Error; err != nil {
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
	var count int64
	if err := w.DB.Raw(
		"SELECT COUNT(*) FROM information_schema.COLUMNS " +
			"WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = 'users' AND COLUMN_NAME = 'integral'").
		Row().Scan(&count); err != nil {
		log.Println("检查 users.integral 列失败：", err)
		return err
	}
	if count > 0 {
		return nil
	}
	if err := w.DB.Exec("ALTER TABLE `users` ADD COLUMN `integral` int(10) NOT NULL DEFAULT 0 COMMENT '用户积分'").Error; err != nil {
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
	var count int64
	if err := w.DB.Raw(
		"SELECT COUNT(*) FROM information_schema.COLUMNS " +
			"WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = 'users' AND COLUMN_NAME = 'frozen_integral'").
		Row().Scan(&count); err != nil {
		log.Println("检查 users.frozen_integral 列失败：", err)
		return err
	}
	if count > 0 {
		return nil
	}
	if err := w.DB.Exec("ALTER TABLE `users` ADD COLUMN `frozen_integral` int(10) NOT NULL DEFAULT 0 COMMENT '用户冻结积分'").Error; err != nil {
		log.Println("添加 users.frozen_integral 列失败：", err)
		return err
	}
	log.Println("users.frozen_integral 列已补齐")
	return nil
}

// integralLogTableDDL 与 gorm AutoMigrate(&model.IntegralLog{}) 的建表产物逐字一致。
const integralLogTableDDL = "CREATE TABLE IF NOT EXISTS `integral_logs` (" +
	"`id` int(10) unsigned NOT NULL AUTO_INCREMENT," +
	"`created_time` int(11) DEFAULT NULL," +
	"`updated_time` int(11) DEFAULT NULL," +
	"`user_id` bigint(20) NOT NULL DEFAULT 0," +
	"`integral` bigint(20) NOT NULL DEFAULT 0," +
	"`after_integral` bigint(20) NOT NULL DEFAULT 0," +
	"`frozen_integral` bigint(20) NOT NULL DEFAULT 0," +
	"`after_frozen_integral` bigint(20) NOT NULL DEFAULT 0," +
	"`order_id` varchar(32) NOT NULL DEFAULT ''," +
	"`remark` varchar(250) NOT NULL DEFAULT ''," +
	"`status` tinyint(1) NOT NULL DEFAULT 0," +
	"`type` tinyint(4) NOT NULL DEFAULT 0," +
	"`task_id` int(10) NOT NULL DEFAULT 0," +
	"PRIMARY KEY (`id`)," +
	"KEY `idx_integral_logs_user_id_id` (`user_id`,`id`)," +
	"KEY `idx_created_time` (`created_time`)," +
	"KEY `idx_updated_time` (`updated_time`)," +
	"KEY `idx_integral_logs_user_id` (`user_id`)," +
	"KEY `idx_integral_logs_order_id` (`order_id`)" +
	") ENGINE=InnoDB DEFAULT CHARSET=utf8mb4"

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
		if err := w.DB.Exec(integralLogTableDDL).Error; err != nil {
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
		{"frozen_integral", "ALTER TABLE `integral_logs` ADD COLUMN `frozen_integral` bigint(20) NOT NULL DEFAULT 0"},
		{"after_frozen_integral", "ALTER TABLE `integral_logs` ADD COLUMN `after_frozen_integral` bigint(20) NOT NULL DEFAULT 0"},
	}
	for _, col := range columns {
		var count int64
		if err := w.DB.Raw(
			"SELECT COUNT(*) FROM information_schema.COLUMNS "+
				"WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = 'integral_logs' AND COLUMN_NAME = ?", col.name).
			Row().Scan(&count); err != nil {
			log.Printf("检查 integral_logs.%s 列失败：%v", col.name, err)
			errs = append(errs, err)
			continue
		}
		if count > 0 {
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
		{"idx_integral_logs_user_id_id", "(`user_id`,`id`)"},
		{"idx_created_time", "(`created_time`)"},
		{"idx_updated_time", "(`updated_time`)"},
		{"idx_integral_logs_user_id", "(`user_id`)"},
		{"idx_integral_logs_order_id", "(`order_id`)"},
	}
	for _, idx := range indexes {
		var count int64
		if err := w.DB.Raw(
			"SELECT COUNT(*) FROM information_schema.STATISTICS "+
				"WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = 'integral_logs' AND INDEX_NAME = ?", idx.name).
			Row().Scan(&count); err != nil {
			log.Printf("检查 integral_logs.%s 索引失败：%v", idx.name, err)
			errs = append(errs, err)
			continue
		}
		if count > 0 {
			continue
		}
		if err := w.DB.Exec("ALTER TABLE `integral_logs` ADD INDEX `" + idx.name + "` " + idx.cols).Error; err != nil {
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
	var count int64
	if err := w.DB.Raw(
		"SELECT COUNT(*) FROM information_schema.COLUMNS " +
			"WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = 'orders' AND COLUMN_NAME = 'integral_amount'").
		Row().Scan(&count); err != nil {
		log.Println("检查 orders.integral_amount 列失败：", err)
		return err
	}
	if count > 0 {
		return nil
	}
	if err := w.DB.Exec("ALTER TABLE `orders` ADD COLUMN `integral_amount` bigint(20) NOT NULL DEFAULT 0 COMMENT '到账积分'").Error; err != nil {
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
	var count int64
	if err := w.DB.Raw(
		"SELECT COUNT(*) FROM information_schema.COLUMNS " +
			"WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = 'users' AND COLUMN_NAME = 'phone_verified'").
		Row().Scan(&count); err != nil {
		log.Println("检查 users.phone_verified 列失败：", err)
		return err
	}
	if count > 0 {
		return nil
	}
	if err := w.DB.Exec("ALTER TABLE `users` ADD COLUMN `phone_verified` tinyint(1) not null default 0").Error; err != nil {
		log.Println("添加 users.phone_verified 列失败：", err)
		return err
	}
	// 列刚建好时的一次性回填（仅在新建列分支执行，不会反复覆盖后台改号后的状态）。
	if err := w.DB.Exec("UPDATE `users` SET `phone_verified` = 1 WHERE `phone` <> ''").Error; err != nil {
		log.Println("回填 users.phone_verified 失败：", err)
		return err
	}
	log.Println("users.phone_verified 列已补齐")
	return nil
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
	if !w.DB.Migrator().HasTable(&model.GeoCrawlDaily{}) {
		if err := w.DB.Set("gorm:table_options", "DEFAULT CHARSET=utf8mb4").
			AutoMigrate(&model.GeoCrawlDaily{}); err != nil {
			log.Println("创建 geo_crawl_daily 表失败：", err)
			return err
		}
		log.Println("geo_crawl_daily 表已补齐")
		return nil
	}
	var colCount int64
	if err := w.DB.Raw(
		"SELECT COUNT(*) FROM information_schema.COLUMNS " +
			"WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = 'geo_crawl_daily' AND COLUMN_NAME = 'place_id'").
		Row().Scan(&colCount); err != nil {
		log.Printf("检查 geo_crawl_daily.place_id 列失败：%v", err)
		return err
	}
	if colCount == 0 {
		if err := w.DB.Exec(
			"ALTER TABLE `geo_crawl_daily` ADD COLUMN `place_id` int(10) unsigned NOT NULL DEFAULT 0").Error; err != nil {
			log.Printf("添加 geo_crawl_daily.place_id 列失败：%v", err)
			return err
		}
		log.Println("geo_crawl_daily.place_id 列已补齐")
	}
	var idxCount int64
	if err := w.DB.Raw(
		"SELECT COUNT(*) FROM information_schema.STATISTICS " +
			"WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = 'geo_crawl_daily' " +
			"AND INDEX_NAME = 'idx_geo_crawl_day_vendor_kind' AND COLUMN_NAME = 'place_id'").
		Row().Scan(&idxCount); err != nil {
		log.Printf("检查 geo_crawl_daily 唯一索引失败：%v", err)
		return err
	}
	if idxCount > 0 {
		return nil
	}
	var oldIdxCount int64
	if err := w.DB.Raw(
		"SELECT COUNT(*) FROM information_schema.STATISTICS " +
			"WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = 'geo_crawl_daily' " +
			"AND INDEX_NAME = 'idx_geo_crawl_day_vendor_kind'").
		Row().Scan(&oldIdxCount); err != nil {
		log.Printf("检查 geo_crawl_daily 旧索引失败：%v", err)
		return err
	}
	if oldIdxCount > 0 {
		if err := w.DB.Exec(
			"ALTER TABLE `geo_crawl_daily` DROP INDEX `idx_geo_crawl_day_vendor_kind`").Error; err != nil {
			log.Printf("删除 geo_crawl_daily 旧索引失败：%v", err)
			return err
		}
	}
	if err := w.DB.Exec(
		"ALTER TABLE `geo_crawl_daily` ADD UNIQUE INDEX `idx_geo_crawl_day_vendor_kind` " +
			"(`statistic_date`, `vendor`, `kind`, `place_id`)").Error; err != nil {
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
	for _, table := range []string{"archives", "archive_drafts", "categories"} {
		if !w.DB.Migrator().HasTable(table) {
			continue
		}
		var count int64
		if err := w.DB.Raw(
			"SELECT COUNT(*) FROM information_schema.COLUMNS "+
				"WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = ? AND COLUMN_NAME = 'json_ld'", table).
			Row().Scan(&count); err != nil {
			log.Printf("检查 %s.json_ld 列失败：%v", table, err)
			return err
		}
		if count > 0 {
			continue
		}
		if err := w.DB.Exec(fmt.Sprintf("ALTER TABLE `%s` ADD COLUMN `json_ld` text default null", table)).Error; err != nil {
			log.Printf("添加 %s.json_ld 列失败：%v", table, err)
			return err
		}
		log.Printf("%s.json_ld 列已补齐", table)
	}
	return nil
}

func getTableEngine(db *gorm.DB, tableName string) (string, error) {
	var tableStatus = make(map[string]interface{})
	db.Raw(fmt.Sprintf("SHOW TABLE STATUS LIKE '%s'", tableName)).Scan(&tableStatus)
	if engine, ok := tableStatus["Engine"].(string); ok {
		return engine, nil
	}
	return "", errors.New("not found engine")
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

// forceChangeArchiveTitle
// 强制修改标题，使其符合mysql 5.6的190长度
func forceChangeArchiveTitle(db *gorm.DB) {
	columnsTypes, err := db.Migrator().ColumnTypes(&model.Archive{})
	if err != nil {
		return
	}

	for _, column := range columnsTypes {
		if column.Name() == "title" {
			if colLen, _ := column.Length(); colLen > 190 {
				// 修改title的长度
				db.Exec("UPDATE `archives` SET `title` = LEFT(`title`, 190) WHERE CHAR_LENGTH(`title`) > 190")
			}
			break
		}
	}
}
