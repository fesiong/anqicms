package model

import (
	"path/filepath"
	"strings"

	"github.com/lib/pq"
)

type ParentPlace struct {
	Id    uint   `json:"id"`
	Title string `json:"title"`
}

type Place struct {
	Id          uint           `json:"id" gorm:"column:id;type:int(10) unsigned not null AUTO_INCREMENT;primaryKey;index:idx_place_biz_sort,priority:3;index:idx_place_region_sort,priority:3;index:idx_place_parent_biz_sort,priority:4;index:idx_place_status_pub_sort,priority:4"`
	CreatedTime int64          `json:"created_time" gorm:"column:created_time;type:bigint(20);autoCreateTime;index:idx_created_time"`
	UpdatedTime int64          `json:"updated_time" gorm:"column:updated_time;type:bigint(20);autoUpdateTime;index:idx_updated_time"`
	Title       string         `json:"title" gorm:"column:title;type:varchar(250) not null;default:''"`
	SeoTitle    string         `json:"seo_title" gorm:"column:seo_title;type:varchar(250) not null;default:''"`
	Keywords    string         `json:"keywords" gorm:"column:keywords;type:varchar(250) not null;default:''"`
	UrlToken    string         `json:"url_token" gorm:"column:url_token;type:varchar(190) not null;default:'';index"`
	Description string         `json:"description" gorm:"column:description;type:varchar(1000) not null;default:''"`
	Content     string         `json:"content" gorm:"column:content;type:longtext default null"`
	ParentId    uint           `json:"parent_id" gorm:"column:parent_id;type:int(10) unsigned not null;default:0;index:idx_parent_id;index:idx_place_parent_biz_sort,priority:1"`
	Sort        uint           `json:"sort" gorm:"column:sort;type:int(10) unsigned not null;default:99;index:idx_sort;index:idx_place_biz_sort,priority:2;index:idx_place_region_sort,priority:2;index:idx_place_parent_biz_sort,priority:3;index:idx_place_status_pub_sort,priority:3"`
	Template    string         `json:"template" gorm:"column:template;type:varchar(250) not null;default:''"`       // 自定义模板
	IsInherit   uint           `json:"is_inherit" gorm:"column:is_inherit;type:int(1) unsigned not null;default:0"` // 模板是否被继承
	Images      pq.StringArray `json:"images" gorm:"column:images;type:text default null"`
	Logo        string         `json:"logo" gorm:"column:logo;type:varchar(250) not null;default:''"`
	Extra       ExtraData      `json:"extra,omitempty" gorm:"column:extra;type:longtext default null"` // 自定义字段
	Latitude    float64        `json:"latitude" gorm:"column:latitude;type:decimal(10,6) not null;default:0"`
	Longitude   float64        `json:"longitude" gorm:"column:longitude;type:decimal(10,6) not null;default:0"`
	Timezone    string         `json:"timezone" gorm:"column:timezone;type:varchar(100) not null;default:''"`
	Status      uint           `json:"status" gorm:"column:status;type:tinyint(1) unsigned not null;default:0;index:idx_place_status_pub_sort,priority:1"`
	// 站群字段：批量建站时写入。BizId=0 且 RegionId=0 表示手工分站，
	// 新逻辑（分站 llms.txt / JSON-LD / 互链）对它们一律无感。
	// gorm tag 用分号形式（;not null）：空格形式会把 not null 混进 TYPE，
	// 列类型被写坏 —— 这是新增字段的硬规矩（老字段的历史债不动）。
	BizId          uint             `json:"biz_id" gorm:"column:biz_id;type:int(10) unsigned;not null;default:0;index:idx_place_biz_id;index:idx_place_biz_sort,priority:1;index:idx_place_parent_biz_sort,priority:2"`
	RegionId       uint             `json:"region_id" gorm:"column:region_id;type:int(10) unsigned;not null;default:0;index:idx_place_region_id;index:idx_place_region_sort,priority:1"`
	Level          uint             `json:"level" gorm:"column:level;type:tinyint(1) unsigned;not null;default:0"`
	Theme          string           `json:"theme" gorm:"column:theme;type:varchar(100);not null;default:''"`
	SiblingsJSON   string           `json:"siblings_json" gorm:"column:siblings_json;type:text default null"`
	ContentVersion int64            `json:"content_version" gorm:"column:content_version;type:bigint(20);not null;default:0"`
	PublishedAt    int64            `json:"published_at" gorm:"column:published_at;type:bigint(20);not null;default:0;index:idx_place_status_pub_sort,priority:2"`
	ExpireAt       int64            `json:"expire_at" gorm:"column:expire_at;type:bigint(20);not null;default:0"`
	FrozenAt       int64            `json:"frozen_at" gorm:"column:frozen_at;type:bigint(20);not null;default:0"`
	Spacer         string           `json:"spacer" gorm:"-"`
	HasChildren    bool             `json:"has_children" gorm:"-"`
	Link           string           `json:"link" gorm:"-"`
	Thumb          string           `json:"thumb" gorm:"-"`
	IsCurrent      bool             `json:"is_current" gorm:"-"`
	Parents        []ParentCategory `json:"parents" gorm:"-"`
	// Warnings 是本次保存产生的确认级警告（R-940：冻结分站改 TDK/正文），
	// 仅随响应返回，不落库。
	Warnings []string `json:"warnings,omitempty" gorm:"-"`
	// 列表展示用的关联名称（仅后台列表响应填充，不落库）。
	BizName    string `json:"biz_name,omitempty" gorm:"-"`
	RegionName string `json:"region_name,omitempty" gorm:"-"`
	RegionPath string `json:"region_path,omitempty" gorm:"-"`

	Children []*Place `json:"children,omitempty" gorm:"-"`
	// IsVirtual 标记不落库的长尾虚拟分站（方案 A MVP）。真实分站恒为 false；
	// 虚拟分站由路由按 token 动态解析，Id=0，不进后台列表/sitemap/llms/批量缓存。
	IsVirtual bool `json:"is_virtual,omitempty" gorm:"-"`
}

func (category *Place) GetThumb(storageUrl, defaultThumb string) string {
	//取第一张
	if len(category.Images) > 0 {
		for i := range category.Images {
			if !strings.HasPrefix(category.Images[i], "http") && !strings.HasPrefix(category.Images[i], "//") {
				category.Images[i] = storageUrl + "/" + strings.TrimPrefix(category.Images[i], "/")
			}
		}
	}
	if category.Logo != "" {
		//如果是一个远程地址，则缩略图和原图地址一致
		if !strings.HasPrefix(category.Logo, "http") && !strings.HasPrefix(category.Logo, "//") {
			category.Logo = storageUrl + "/" + strings.TrimPrefix(category.Logo, "/")
		}
		if strings.HasPrefix(category.Logo, storageUrl) && !strings.HasSuffix(category.Logo, ".svg") {
			paths, fileName := filepath.Split(category.Logo)
			category.Thumb = paths + "thumb_" + fileName
		} else {
			category.Thumb = category.Logo
		}
	} else if defaultThumb != "" {
		category.Thumb = defaultThumb
		if !strings.HasPrefix(category.Thumb, "http") && !strings.HasPrefix(category.Thumb, "//") {
			category.Thumb = storageUrl + "/" + strings.TrimPrefix(category.Thumb, "/")
		}
		paths, fileName := filepath.Split(category.Thumb)
		category.Thumb = paths + "thumb_" + fileName
	}

	return category.Thumb
}
