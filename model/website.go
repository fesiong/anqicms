package model

import (
	"kandaoni.com/anqicms/config"
)

type Website struct {
	Id           uint               `json:"id" gorm:"column:id;type:int(10) unsigned not null AUTO_INCREMENT;primaryKey"`
	CreatedTime  int64              `json:"created_time" gorm:"column:created_time;type:bigint(20);autoCreateTime;index:idx_created_time"`
	UpdatedTime  int64              `json:"updated_time" gorm:"column:updated_time;type:bigint(20);autoUpdateTime;index:idx_updated_time"`
	RootPath     string             `json:"root_path" gorm:"column:root_path;type:varchar(190) not null;default:''"`
	Name         string             `json:"name" gorm:"column:name;type:varchar(128) not null;default:''"`
	Mysql        config.MysqlConfig `json:"mysql" gorm:"column:mysql;type:text;default null"` // 数据库连接配置（JSON，含 driver/sslmode），无列变更
	TokenSecret  string             `json:"token_secret" gorm:"column:token_secret;type:varchar(128) not null;default:''"`
	Status       uint               `json:"status" gorm:"column:status;type:tinyint(1) unsigned not null;default:0"`
	ParentId     uint               `json:"parent_id" gorm:"column:parent_id;type:int(10) not null;default:0"`
	SyncTime     int64              `json:"sync_time" gorm:"column:sync_time;type:bigint(20);default:0"`
	LanguageIcon string             `json:"language_icon" gorm:"column:language_icon;type:varchar(255) not null;default:''"` // 图标
	Language     string             `json:"language" gorm:"-"`
	BaseUrl      string             `json:"base_url" gorm:"-"`
}
