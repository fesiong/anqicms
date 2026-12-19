package request

// PlaceBatchGenerateRequest 是「批量建站」请求。
//
// 语义按规格 R-306~R-319：
//   - Regions × BizIds 叉乘出待建分站清单（R-307）；
//   - DryRun=true 只出清单不落库；
//   - Publish=true 建站即发布（Status=1、PublishedAt=now）。
//
// 字段名刻意与 MCP 侧暴露的参数名一致（regions/biz_ids/theme/publish/
// dry_run/domain_mode），避免同一件事在两套接口里叫两个名字。
type PlaceBatchGenerateRequest struct {
	// Regions 是要建站的区域 id 列表（省 / 市 / 区县）。
	Regions []uint `json:"regions"`
	// BizIds 是业务线 id 列表；与 Regions 叉乘。可为空：为空时每个区域生成 1 个
	// 不绑定业务线（biz_id=0、biz_name=""、title=区域名）的分站。
	BizIds []uint `json:"biz_ids"`
	// Theme 是模板档位（place/theme/{theme}.html），空=不指定。
	Theme string `json:"theme"`
	// Publish=true 时建站即发布。
	Publish bool `json:"publish"`
	// DryRun=true 时只返回清单，不写库。
	DryRun bool `json:"dry_run"`
	// DomainMode 是域名模式（directory/subdomain）；
	// 显式传入且与站点当前配置不一致时整批拒绝。
	DomainMode string `json:"domain_mode"`
}

// PlaceBatchDeleteRequest 是「批量删除分站」请求。
//
// confirm=false 只预览（返回将删除的清单），confirm=true 才真删（R-321）。
type PlaceBatchDeleteRequest struct {
	Regions []uint `json:"regions"`
	BizIds  []uint `json:"biz_ids"`
	Confirm bool   `json:"confirm"`
}
