package model

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"

	"gorm.io/gorm"
)

// AiArticlePlanKeywordHash 计算写作计划关键词的 SHA-256 小写十六进制摘要。
//
// 唯一键为什么不直接建在 (type, keyword, place_id) 上：
// keyword 是 varchar(250) utf8mb4，按字段最大长度校验的索引数据长度是
// 1(type tinyint) + 250*4(keyword) + 4(place_id) = 1005 字节，超过
// MyISAM 的 1000 字节上限与 InnoDB COMPACT 的 767 字节上限，老库升级时
// 会直接报 Error 1071。截断成 keyword(190) 前缀索引又会把仅第 191 个字符
// 不同的关键词误判为重复。
//
// 改成对完整关键词算摘要（char(64) 在 utf8mb4 下最多 256 字节，联合索引
// 1 + 256 + 4 = 261 字节），保留 utf8mb4、250 字符容量与完整关键词判重语义。
// 先 ToLower 再摘要：历史索引挂在 *_ci 排序规则上，大小写不同原本也视为重复。
func AiArticlePlanKeywordHash(keyword string) string {
	sum := sha256.Sum256([]byte(strings.ToLower(keyword)))
	return hex.EncodeToString(sum[:])
}

type AiArticlePlan struct {
	Id          uint   `json:"id" gorm:"column:id;type:int(10) unsigned not null AUTO_INCREMENT;primaryKey"`
	CreatedTime int64  `json:"created_time" gorm:"column:created_time;type:bigint(20);autoCreateTime;index:idx_created_time"`
	UpdatedTime int64  `json:"updated_time" gorm:"column:updated_time;type:bigint(20);autoUpdateTime;index:idx_updated_time"`
	Type        int    `json:"type" gorm:"column:type;type:tinyint(1)  not null;default:0;index:idx_type"` // 0 预设无用，1 AI写作，2 AI翻译，3，AI改写，4 自媒体重写
	ReqId       int64  `json:"req_id" gorm:"column:req_id;type:bigint(20) not null;default:0"`             // 服务端返回的可查询ID
	Language    string `json:"language" gorm:"column:language;type:varchar(10) not null;default:''"`
	ToLanguage  string `json:"to_language" gorm:"column:to_language;type:varchar(10) not null;default:''"`
	Keyword     string `json:"keyword" gorm:"column:keyword;type:varchar(250) not null;default:''"`
	// KeywordHash 是 keyword 规范化（小写）后的 SHA-256 十六进制摘要。
	// 唯一键 uk_ai_plan_type_keyword_place 建在 (type, keyword_hash, place_id) 上，
	// 由 provider 的 ensureAiArticlePlanSchema 显式维护（不在 gorm tag 里声明：
	// gorm AutoMigrate 只会按索引名判存在，遇到历史同名索引时不会纠正列定义）。
	KeywordHash string `json:"-" gorm:"column:keyword_hash;type:char(64) not null;default:''"`
	Demand      string `json:"demand" gorm:"column:demand;type:text default null"`                     // demand最多支持250字
	ArticleId   int64  `json:"article_id" gorm:"column:article_id;type:bigint(20) not null;default:0"` // 生成的文章ID
	PayCount    int64  `json:"pay_count" gorm:"column:pay_count;type:int(10) not null;default:0"`      // 这篇文章需要支付的数量，1000字等于1篇
	UseSelf     bool   `json:"use_self" gorm:"column:use_self;type:tinyint(1)  not null;default:0"`    // 0 安企，1 自己的。
	Status      int    `json:"status" gorm:"column:status;type:tinyint(1)  not null;default:0"`        // 0 未使用，1 已推送进行中，2已完成，4写作出错
	// PlaceId 是写作计划归属的分站（R-801）：最小写作单元 = 分站 × 关键词。
	// 唯一键 (type, keyword_hash, place_id) 防止同一分站重复规划同一关键词。
	PlaceId uint `json:"place_id" gorm:"column:place_id;type:int(10) unsigned;not null;default:0"`
	// SyncCount 是 doing 状态下已被 cron 轮询的次数，LastSyncTime 是最近一次
	// 轮询的时间戳（秒）。二者用于轮询退避（30s→120s→600s→3600s→86400s）
	// 与放弃判定（10 次 / 2 天仍 doing 则标记 error），避免长期 doing 的计划
	// 被每分钟全量重复轮询。老库由 provider 的 ensureAiArticlePlanSchema 幂等补列。
	SyncCount    int   `json:"sync_count" gorm:"column:sync_count;type:int(10) not null;default:0"`
	LastSyncTime int64 `json:"last_sync_time" gorm:"column:last_sync_time;type:bigint(20) not null;default:0"`

	Title string `json:"title" gorm:"-"`
}

// BeforeSave 在写入前补算 keyword_hash，覆盖 Save/Create 全部写入口，
// 避免漏算后唯一索引形同虚设（空摘要只会在第二条时撞索引，且报错有误导性）。
func (p *AiArticlePlan) BeforeSave(tx *gorm.DB) error {
	p.KeywordHash = AiArticlePlanKeywordHash(p.Keyword)
	return nil
}
