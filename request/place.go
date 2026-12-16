package request

import (
	"github.com/lib/pq"
	"kandaoni.com/anqicms/model"
)

// PlaceRequest 城市站保存请求。指针字段语义见 request/archive.go 顶部注释：
// nil = 没提这个字段（保持原值），非 nil = 明确写入（含 0 / 空串）。
//
// 城市站是「改一个字段清空一整条记录」最严重的端点：Title/UrlToken 之外
// 全是逐字段无条件赋值，而 UrlToken 在未传时还会用空 Title 重新生成拼音，
// 于是「把城市停用」会顺带把它的 URL 改掉，旧链接直接 404。
//
// Extra 保持值类型（map），nil 天然表示「没提」——不需要指针。
type PlaceRequest struct {
	Id          uint            `json:"id"`              // 城市 ID
	Title       *string         `json:"title"`           // 城市名称
	SeoTitle    *string         `json:"seo_title"`       // SEO 标题（默认城市名称）
	Keywords    *string         `json:"keywords"`        // 关键词
	UrlToken    *string         `json:"url_token"`       // URL 别名；不传=保持原值，传空串=按标题重新生成
	Description *string         `json:"description"`     // 描述
	Content     *string         `json:"content"`         // 内容
	ParentId    *uint           `json:"parent_id"`       // 父级 ID
	Sort        *uint           `json:"sort"`            // 排序，数值越小越靠前
	Template    *string         `json:"template"`        // 自定义模板
	IsInherit   *uint           `json:"is_inherit"`      // 下级是否继承模板
	Images      *pq.StringArray `json:"images"`          // 城市图片列表
	Logo        *string         `json:"logo"`            // 图标
	Extra       model.ExtraData `json:"extra,omitempty"` // 城市自定义字段
	Latitude    *float64        `json:"latitude"`        // 纬度
	Longitude   *float64        `json:"longitude"`       // 经度
	Timezone    *string         `json:"timezone"`        // 时区
	Status      *uint           `json:"status"`          // 启用状态：0=停用，1=启用
	// 站群相关字段（批量建站产生）：
	BizId       *uint   `json:"biz_id"`       // 业务线 ID
	RegionId    *uint   `json:"region_id"`    // 区域（省/市/区县）ID
	Level       *uint   `json:"level"`        // 分站层级：1=市级，2=区县级
	Theme       *string `json:"theme"`        // 模板档位
	PublishedAt *int64  `json:"published_at"` // 发布时间戳，0=未发布
	ExpireAt    *int64  `json:"expire_at"`    // 到期时间戳，0=永不过期

	// SuppressPush 供批量建站内部使用：抑制单条保存时的自动推送，
	// 由批量流程按 100 条/分钟统一限速推送（R-316）。
	// 批量建站一次可能建几百个站，逐个立即推送会被推送接口限流，
	// 而且几百个 goroutine 同时推会打乱推送顺序。
	SuppressPush bool `json:"suppress_push" ast:"-"`

	// SuppressSitemap 供批量建站内部使用：抑制单条保存时的分站 sitemap 重建，
	// 由批量流程在全部建完之后统一重建一次。
	//
	// 每次重建都会把所有已发布分站连同它们绑定的文章重新算一遍并写盘；
	// 一次批量建几百个站，逐个重建就是几百次全量重建。
	//
	// json:"-"：这是内部开关，不接受外部传入（外部传了也没意义，
	// 反而会让人以为"批量建站不更新 sitemap"）。
	SuppressSitemap bool `json:"-" ast:"-"`

	// SuppressSiblings 供批量建站内部使用：抑制单条保存时的同市互链重算，
	// 由批量流程在全部建完之后按城市统一重算一次（R-701）。
	SuppressSiblings bool `json:"-" ast:"-"`

	UpdateAll bool `json:"update_all" ast:"-"`
	// Partial 走 PATCH 语义：只覆盖显式传入的字段，未传的一律保持原值。
	// 与 UpdateAll 互为反向开关，且优先——控制器用 req.UpdateAll = !req.Partial 归一。
	Partial bool `json:"partial" ast:"-"`
}

type PlaceDeleteRequest struct {
	Id      uint `json:"id"`      // 城市 ID
	Confirm bool `json:"confirm"` // 冻结分站（FrozenAt>0）删除必须显式传 true（R-323）
}
