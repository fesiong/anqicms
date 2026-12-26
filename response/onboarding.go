package response

// OnboardingStep 是新手任务清单中的一步。步骤标题、说明与缺失项文案由前端按 locale 映射，
// 服务端只返回事实与权限判定结果。
type OnboardingStep struct {
	Key        string   `json:"key"`
	Required   bool     `json:"required"`
	Applicable bool     `json:"applicable"`
	Done       bool     `json:"done"`
	CanAct     bool     `json:"can_act"`
	Target     string   `json:"target"`
	Missing    []string `json:"missing"`
}

// OnboardingStatus 是后台首页新手任务清单的完整状态（按站点真实数据推导，不做持久化）。
type OnboardingStatus struct {
	Stage         string           `json:"stage"`
	Eligible      bool             `json:"eligible"`
	Dismissed     bool             `json:"dismissed"`
	RequiredTotal int              `json:"required_total"`
	RequiredDone  int              `json:"required_done"`
	PreviewURL    string           `json:"preview_url"`
	Steps         []OnboardingStep `json:"steps"`
}
