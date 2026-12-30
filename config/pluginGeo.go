package config

// GeoProfile 是实体在第三方平台的权威档案，对应 JSON-LD 的 sameAs。
//
// 为什么要带 Type：sameAs 只说明「这也是我」，不说明「我在这儿的身份」。
// 百科条目、地图商户页、工商登记页、公众号、代码仓库的可信度与用途完全不同，
// 审计要按类型分别判定覆盖率（G-24/G-25），混成一个 []string 就判不了。
type GeoProfile struct {
	Type string `json:"type"` // baike=百科 map=地图 business=工商 wechat=公众号 github=代码托管 other=其它
	Url  string `json:"url"`  // 完整 URL
}

// GeoCredential 是企业的资质/许可，对应 JSON-LD 的 hasCredential。
type GeoCredential struct {
	Name   string `json:"name"`   // 资质名称，如「营业执照」「食品经营许可证」
	Issuer string `json:"issuer"` // 颁发机构
	Number string `json:"number"` // 证书编号（可空）
	Date   string `json:"date"`   // 取得/有效期，自由文本（可空）
}

// GeoManualReview 是一条人工判读结论。
//
// 标准里有几项机器判不了：答案块是否「结论性」(G-12)、引用的来源是否
// 「原始发布方」(G-19)、具名引述是否真实(G-22)、五处载体是否一致(G-24)。
// 机器只给候选与证据，管理员确认后才写这里；没有记录就一律记 unknown，
// 不能默认当作 pass —— 那等于把「没检查」伪装成「检查通过」。
type GeoManualReview struct {
	Verdict   string `json:"verdict"` // pass | fail（空=未确认）
	Note      string `json:"note"`    // 人工说明
	UpdatedAt int64  `json:"updated_at"`
}

// PluginGeoConfig 是站点的 GEO 实体单一事实源（settings 表 key = "geo" 的一行 JSON）。
//
// 存在的理由：企业名称/地址/电话/资质原先散在三处（SystemConfig、ContactConfig、
// PluginJsonLdConfig），三份各说各话时，JSON-LD、页脚、联系页、llms.txt 会输出
// 互相矛盾的事实，G-24（五处载体一致性）与 G-25（实体唯一性）必然不过。
// 这里集中存一份，其余消费点只读这一份；旧三处仅作为首次迁移的种子。
type PluginGeoConfig struct {
	Open    bool   `json:"open"`    // 是否启用 GEO 实体配置（关闭时消费点回落旧配置）
	Version string `json:"version"` // 结构版本，便于后续迁移判断

	// ---- 实体标识 ----
	EntityType       string `json:"entity_type"`       // Organization | Person
	OrganizationType string `json:"organization_type"` // Corporation / LocalBusiness / NGO ...（EntityType=Organization 时有效）
	Name             string `json:"name"`              // 对外的企业名称（与站点名可不同）
	LegalName        string `json:"legal_name"`        // 工商全称（营业执照上的名称）
	// UnifiedSocialCreditCode 是统一社会信用代码，进 JSON-LD 的 taxID。
	// 它是「同一个实体」最硬的证据，G-25 主要看它。
	UnifiedSocialCreditCode string `json:"unified_social_credit_code"`
	FoundingDate            string `json:"founding_date"` // 成立日期 YYYY-MM-DD
	Url                     string `json:"url"`           // 官网地址（空则回落 System.BaseUrl）
	Logo                    string `json:"logo"`          // Logo 图片地址（可相对，输出时补全）
	Description             string `json:"description"`   // 一句话实体描述，进 JSON-LD description

	// ---- 联系方式 ----
	Telephone       string `json:"telephone"`        // 对外电话（含区号）
	Email           string `json:"email"`            // 对外邮箱
	StreetAddress   string `json:"street_address"`   // 街道地址
	AddressLocality string `json:"address_locality"` // 城市
	AddressRegion   string `json:"address_region"`   // 省/州
	PostalCode      string `json:"postal_code"`      // 邮编
	AddressCountry  string `json:"address_country"`  // 国家代码，如 CN
	GeoLatitude     string `json:"geo_latitude"`     // 纬度
	GeoLongitude    string `json:"geo_longitude"`    // 经度
	// AreaServed 是服务区域，JSON-LD 的 areaServed；审计看它是否非空且与栏目覆盖不矛盾。
	AreaServed []string `json:"area_served"`

	// ---- 资质与第三方档案 ----
	Credentials []GeoCredential `json:"credentials"` // hasCredential
	SameAs      []GeoProfile    `json:"same_as"`     // sameAs（带类型）

	// ---- 表述约束 ----
	// RequiredPhrases 是必须出现的表述（如工商全称、备案号），审计逐页扫。
	RequiredPhrases []string `json:"required_phrases"`

	// BannedPhrases 是 GEO 的禁用表述词表（json key = geo_banned_phrases）。
	// 用途有两处：保存文章时提示，以及审计页面文本时提示；后者目前只作为
	// 证据，不参与打分。它与 System.SensitiveWords 是两套东西：
	//   - 敏感词命中会拦截发布/改写正文（内容审核），
	//   - 这里的词只提示，由编辑自行判断（GEO 表述质量）。
	// 混进敏感词库会让「最专业」这类正常营销语直接把文章卡住发不出去。
	BannedPhrases []string `json:"geo_banned_phrases"`

	// ForbiddenPhrasesLegacy 是旧版字段名（json = forbidden_phrases）。
	//
	// 以前同一份「绝对化用语」清单存在这个键下，但没有任何代码消费它。
	// 为了不丢老库里的词表，LoadGeoSetting 会把它并入 BannedPhrases；
	// 新保存只写 geo_banned_phrases，这个字段不再出现在接口参数里。
	ForbiddenPhrasesLegacy []string `json:"forbidden_phrases,omitempty" ast:"-"`

	// ---- 迁移与人工判读 ----
	SeedsResolved   bool   `json:"seeds_resolved"`    // 是否已完成「逐字段选以哪份为准」
	SeedsResolvedAt int64  `json:"seeds_resolved_at"` // 完成时间
	SeedSource      string `json:"seed_source"`       // 备份用：迁移时的整体推荐来源 json_ld|contact|system
	// SeedChoices 记录首次迁移时每个字段选了哪份旧配置（field → system|contact|json_ld）。
	// 迁移后旧配置不再参与输出，这张表是管理员事后核对「某个值当初取自哪里」的唯一凭据；
	// 不落库的话确认页只能显示一句「已确认」，用户无从知道逐字段选了什么。
	SeedChoices map[string]string `json:"seed_choices"`
	// SeedSkipped 记录首次迁移时选了但来源为空的字段（未写入，实体保留原值）。
	SeedSkipped []string `json:"seed_skipped"`
	// Manual 是人工判读结论表，key = 检查项 id（如 G-12）。
	Manual map[string]GeoManualReview `json:"manual"`
}
