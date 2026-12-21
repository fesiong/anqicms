package model

import (
	"database/sql/driver"
	"encoding/json"
	"os"
	"strings"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"kandaoni.com/anqicms/config"
	"kandaoni.com/anqicms/library/dialect"
)

// 模型类型（模块 = 内容模型，决定前台按什么模板与 schema 渲染）。
//
// 历史上这个语义靠 `ModuleId == 2` 硬编码表达，散落在 controller/api.go、
// provider/{apiService,jsonLd,archive,statistics}.go 五处。问题在于：
//   - 模块 id 是自增的，删了重建、导入站点后未必还是 2；
//   - 「产品」是语义，2 是实现细节，任何调整模型顺序的操作都会让商品页
//     静默按文章渲染（不报错、不崩溃，只是价格区块和 Product 结构化数据消失）；
//   - 反过来，用户把 1 号模型改名成「产品」也不会生效。
//
// 2026-10-29 起改为显式字段 modules.kind。
const (
	// ModuleKindArticle 文章：默认类型。
	ModuleKindArticle = "article"
	// ModuleKindProduct 产品：有价格/库存/SKU，前台按 Product 渲染。
	ModuleKindProduct = "product"
)

type Module struct {
	Id             uint         `json:"id" gorm:"column:id;type:int(10) unsigned not null AUTO_INCREMENT;primaryKey"`
	CreatedTime    int64        `json:"created_time" gorm:"column:created_time;type:bigint(20);autoCreateTime;index:idx_created_time"`
	UpdatedTime    int64        `json:"updated_time" gorm:"column:updated_time;type:bigint(20);autoUpdateTime;index:idx_updated_time"`
	TableName      string       `json:"table_name" gorm:"column:table_name;type:varchar(50) not null;default:''"`
	Kind           string       `json:"kind" gorm:"column:kind;type:varchar(20) not null;default:'article'"`
	Name           string       `json:"name" gorm:"column:name;type:varchar(50) not null;default:''"`
	UrlToken       string       `json:"url_token" gorm:"column:url_token;type:varchar(50) not null;default:''"` // 定义
	Title          string       `json:"title" gorm:"column:title;type:varchar(250) not null;default:''"`
	Keywords       string       `json:"keywords" gorm:"column:keywords;type:varchar(250) not null;default:''"`
	Description    string       `json:"description" gorm:"column:description;type:varchar(1000) not null;default:''"`
	Fields         moduleFields `json:"fields" gorm:"column:fields;type:longtext default null"`
	CategoryFields moduleFields `json:"category_fields" gorm:"column:category_fields;type:longtext default null"`
	IsSystem       int          `json:"is_system" gorm:"column:is_system;type:tinyint(1) unsigned not null;default:0"`
	//	TitleName      string       `json:"title_name" gorm:"column:title_name;type:varchar(50) not null;default:''"` // 已废弃
	Status uint `json:"status" gorm:"column:status;type:tinyint(1) unsigned not null;default:0"`

	Database string `json:"-" gorm:"-"`
	Link     string `json:"link" gorm:"-"`
}

type moduleFields []config.CustomField

func (a moduleFields) Value() (driver.Value, error) {
	// nil 表示「这个模型没配置字段」，应落成 SQL NULL 而不是字符串 "null"。
	// json.Marshal(nil slice) 产出字面量 null，写进库后：
	//   1. 外部读库的人看到的是 4 个字符，而不是空值；
	//   2. 任何 json.Unmarshal 到非指针结构的消费方都会报
	//      "cannot unmarshal null into Go value of type []config.CustomField"。
	// 实测曾把 id=3652 的 fields 写成 "null"。
	// 注意只判 nil：空切片（[]）有「显式清空字段配置」的语义，必须照常序列化成 "[]"。
	if a == nil {
		return nil, nil
	}
	return json.Marshal(a)
}

// Scan 读库。必须能吃 NULL：字段列允许 NULL（type:longtext default null），
// database/sql 对 NULL 传的是无类型 nil，原来的 `data.([]byte)` 会直接 panic。
// 同时兼容历史脏数据：早先 Value() 把 nil 切片写成了字符串 "null"。
func (a *moduleFields) Scan(data interface{}) error {
	if data == nil {
		*a = nil
		return nil
	}
	var raw []byte
	switch v := data.(type) {
	case []byte:
		raw = v
	case string:
		raw = []byte(v)
	default:
		*a = nil
		return nil
	}
	if len(raw) == 0 || string(raw) == "null" {
		*a = nil
		return nil
	}
	return json.Unmarshal(raw, a)
}

func (m *Module) Migrate(tx *gorm.DB, tplPath string, focus bool) {
	d := dialect.Of(tx)
	isPG := d.Kind() == dialect.Postgres
	if !tx.Migrator().HasTable(m.TableName) {
		if isPG {
			tx.Exec("CREATE TABLE IF NOT EXISTS " + d.QuoteIdent(m.TableName) +
				` ("id" bigserial NOT NULL, PRIMARY KEY ("id"))`)
		} else {
			tx.Exec(dialect.Q(tx, "CREATE TABLE `?` (`id` bigint(20) NOT NULL AUTO_INCREMENT, PRIMARY KEY (`id`)) DEFAULT CHARSET=utf8mb4;"), gorm.Expr(m.TableName))
		}
	}
	// 根据表单字段，生成数据
	for _, field := range m.Fields {
		field.CheckSetFilter()
		column := field.GetFieldColumn()
		if !m.HasColumn(tx, field.FieldName) {
			if isPG {
				// PostgreSQL 不接受 ? 作为标识符占位符，列定义由方言翻译后补列。
				def := strings.TrimPrefix(column, "`"+field.FieldName+"` ")
				_ = dialect.AddColumnIfMissingMySQL(tx, m.TableName, field.FieldName, def)
			} else {
				//创建语句
				tx.Exec("ALTER TABLE ? ADD COLUMN ?", clause.Table{Name: m.TableName}, gorm.Expr(column))
			}
		} else if focus {
			if isPG {
				// PostgreSQL 没有 MODIFY COLUMN：拆出类型后走 ALTER COLUMN ... TYPE。
				if pgType := moduleColumnTypeDef(column, field.FieldName); pgType != "" {
					_ = tx.Exec("ALTER TABLE " + d.QuoteIdent(m.TableName) +
						" ALTER COLUMN " + d.QuoteIdent(field.FieldName) + " TYPE " + pgType).Error
				}
			} else {
				//更新语句
				tx.Exec("ALTER TABLE ? MODIFY COLUMN ?", clause.Table{Name: m.TableName}, gorm.Expr(column))
			}
		}

		if field.IsFilter {
			idxName := "idx_" + field.FieldName
			if !m.HasIndex(tx, idxName) {
				if isPG {
					_ = dialect.AddIndexIfMissing(tx, m.TableName, idxName, false, field.FieldName)
				} else {
					tx.Exec("CREATE INDEX `?` ON `?` (`?`)", gorm.Expr(idxName), gorm.Expr(m.TableName), gorm.Expr(field.FieldName))
				}
			}
		}
	}
	// 检查模板文件夹是否存在，不存在，则创建
	_, err := os.Stat(tplPath)
	if err != nil && os.IsNotExist(err) {
		// 还需要考虑扁平化的情况
		dir2 := tplPath + "_detail.html"
		_, err = os.Stat(dir2)
		if err != nil {
			// 创建文件夹
			os.Mkdir(tplPath, os.ModePerm)
			// 创建文件
			os.WriteFile(tplPath+"/detail.html", []byte(m.TableName), os.ModePerm)
			os.WriteFile(tplPath+"/index.html", []byte(m.TableName), os.ModePerm)
			os.WriteFile(tplPath+"/list.html", []byte(m.TableName), os.ModePerm)
		}
	}
}

// moduleColumnTypeDef 从 GetFieldColumn 生成的 MySQL 列定义（形如 "`x` varchar(190) DEFAULT NULL"）
// 中提取类型部分并翻译为 PostgreSQL 类型，供 ALTER COLUMN ... TYPE 使用。
func moduleColumnTypeDef(column, fieldName string) string {
	def := strings.TrimPrefix(column, "`"+fieldName+"` ")
	upper := strings.ToUpper(def)
	if idx := strings.Index(upper, " DEFAULT "); idx >= 0 {
		def = def[:idx]
	}
	return dialect.TranslateMySQLType(strings.TrimSpace(def))
}

func (m *Module) HasColumn(tx *gorm.DB, field string) bool {
	if dialect.Of(tx).Kind() == dialect.Postgres {
		exists, err := dialect.Of(tx).ColumnExists(tx, m.TableName, field)
		return err == nil && exists
	}
	var count int64
	tx.Raw(
		"SELECT count(*) FROM INFORMATION_SCHEMA.columns WHERE table_schema = ? AND table_name = ? AND column_name = ?",
		m.Database, m.TableName, field,
	).Row().Scan(&count)

	return count > 0
}

func (m *Module) HasIndex(tx *gorm.DB, name string) bool {
	if dialect.Of(tx).Kind() == dialect.Postgres {
		exists, err := dialect.Of(tx).IndexExists(tx, m.TableName, name)
		return err == nil && exists
	}
	var count int64
	tx.Raw(
		"SELECT count(*) FROM information_schema.statistics WHERE table_schema = ? AND table_name = ? AND index_name = ?",
		m.Database, m.TableName, name,
	).Row().Scan(&count)

	return count > 0
}
