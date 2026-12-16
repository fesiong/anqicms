package library

// RobotsAgentsByKind 返回某蜘蛛类别在自动 robots.txt 中逐个点名的 User-agent 名单（R-1002）。
//
// 名单直接从 AICrawlers / searchEngineNames 的 RobotsAgent 字段派生，
// 与 GetSpiderKind 同源：新增 UA 只需在登记表补一条带 RobotsAgent 的记录，
// HTTP 拦截（403）与 robots 分组不会漂移（R-1005）。
func RobotsAgentsByKind(kind string) []string {
	agents := make([]string, 0, 16)
	for _, rule := range searchEngineNames {
		if rule.Kind == kind && rule.RobotsAgent != "" {
			agents = append(agents, rule.RobotsAgent)
		}
	}
	for _, c := range AICrawlers {
		if c.Kind == kind && c.RobotsAgent != "" {
			agents = append(agents, c.RobotsAgent)
		}
	}
	return agents
}
