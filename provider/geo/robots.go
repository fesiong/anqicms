package geo

import (
	"net/url"
	"strings"
)

// RobotsRule 是一条 Allow/Disallow 规则。
type RobotsRule struct {
	Allow bool
	Path  string
}

// RobotsGroup 是 RFC 9309 的一个用户代理组。
type RobotsGroup struct {
	Agents []string
	Rules  []RobotsRule
}

// Robots 是解析后的 robots.txt。
type Robots struct {
	Groups     []RobotsGroup
	Sitemaps   []string
	StatusCode int
	Raw        string
	// Unavailable 表示 robots.txt 不可用（5xx/网络错误）。RFC 9309 规定
	// 此时按「完全禁止」保守处理，但审计要区分「站点禁止」与「站点坏了」。
	Unavailable bool
}

// 常用 AI/搜索爬虫 UA。判定 G-02 时逐个跑，任何一个被 Disallow: / 挡住
// 都算不通过 —— 只测 Googlebot 会让「只拦 AI」的站点蒙混过关。
var CrawlAgents = []struct {
	Name string
	Kind string // search=检索类 train=训练类 user=用户触发类
}{
	{"OAI-SearchBot", "search"},
	{"ChatGPT-User", "user"},
	{"GPTBot", "train"},
	{"Claude-SearchBot", "search"},
	{"Claude-User", "user"},
	{"ClaudeBot", "train"},
	{"PerplexityBot", "search"},
	{"Perplexity-User", "user"},
	{"Googlebot", "search"},
	{"bingbot", "search"},
	{"Baiduspider", "search"},
	{"CCBot", "train"},
	{"Google-Extended", "train"},
}

// ParseRobots 解析 robots.txt。
//
// 只实现 RFC 9309 里与判定相关的部分：分组、Allow/Disallow、最具体匹配优先、
// 等价时 Allow 优先、通配符 * 与结尾 $。Crawl-delay 等字段与本审计无关，直接忽略。
func ParseRobots(body string) *Robots {
	r := &Robots{Raw: body}
	var current *RobotsGroup
	// 连续的 User-agent 行属于同一组；遇到规则行后再出现 User-agent
	// 就是新的一组。用一个标记记录「本组是否已经收过规则」。
	groupHasRules := false

	flush := func() {
		if current != nil && len(current.Agents) > 0 {
			r.Groups = append(r.Groups, *current)
		}
		current = nil
		groupHasRules = false
	}

	for _, line := range strings.Split(body, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		// 行内注释：值里出现 # 之后的部分丢弃（路径里带 # 的情况极罕见，
		// 且 RFC 允许把 # 当注释起始）。
		if idx := strings.Index(line, "#"); idx >= 0 {
			line = strings.TrimSpace(line[:idx])
			if line == "" {
				continue
			}
		}
		colon := strings.Index(line, ":")
		if colon <= 0 {
			continue
		}
		key := strings.ToLower(strings.TrimSpace(line[:colon]))
		value := strings.TrimSpace(line[colon+1:])

		switch key {
		case "user-agent":
			if current == nil || groupHasRules {
				flush()
				current = &RobotsGroup{}
			}
			current.Agents = append(current.Agents, strings.ToLower(value))
		case "allow", "disallow":
			if current == nil {
				continue
			}
			groupHasRules = true
			// `Disallow:` 空值表示不施加限制；`Allow:` 空值同理，都不要当成规则。
			if value == "" {
				continue
			}
			current.Rules = append(current.Rules, RobotsRule{
				Allow: key == "allow",
				Path:  value,
			})
			groupHasRules = true
		case "sitemap":
			if value != "" {
				r.Sitemaps = append(r.Sitemaps, value)
			}
		}
	}
	flush()
	return r
}

// groupFor 找出适用于该 UA 的规则组。
//
// RFC 9309：先按 UA token 做「不区分大小写的子串匹配」，取匹配长度最长的一组；
// 都没有匹配时才用 `*` 组。多个组都匹配同一 UA 时，标准允许合并，这里取
// 最长匹配的那一组（与 Google 的实现一致，判定更保守）。
func (r *Robots) groupFor(agent string) *RobotsGroup {
	agent = strings.ToLower(agent)
	var best *RobotsGroup
	bestLen := -1
	var wildcard *RobotsGroup
	for i := range r.Groups {
		g := &r.Groups[i]
		for _, a := range g.Agents {
			if a == "*" {
				if wildcard == nil {
					wildcard = g
				}
				continue
			}
			// token 匹配：UA 全名或 UA 里的产品 token 命中即可。
			if strings.Contains(agent, a) && len(a) > bestLen {
				best = g
				bestLen = len(a)
			}
		}
	}
	if best != nil {
		return best
	}
	return wildcard
}

// Allowed 判断某 UA 是否可以抓取 path。
//
// 返回值含义与 robots 语义一致：true = 允许抓取。
// robots 无规则（空文件）或没有匹配组 = 允许。
func (r *Robots) Allowed(agent, path string) bool {
	g := r.groupFor(agent)
	if g == nil || len(g.Rules) == 0 {
		return true
	}
	if path == "" {
		path = "/"
	}
	// 去掉 query 以外的东西不必要：robots 匹配包含 query。
	bestLen := -1
	bestAllow := true
	for _, rule := range g.Rules {
		if !robotsMatch(rule.Path, path) {
			continue
		}
		// 具体长度按规则里非通配字符数算，长度相同 Allow 优先。
		l := len(strings.TrimSuffix(strings.TrimSuffix(rule.Path, "$"), "*"))
		if l > bestLen || (l == bestLen && rule.Allow && !bestAllow) {
			bestLen = l
			bestAllow = rule.Allow
		}
	}
	if bestLen < 0 {
		return true
	}
	return bestAllow
}

// robotsMatch 按 RFC 9309 做路径匹配：支持 `*` 通配与结尾 `$`。
func robotsMatch(pattern, path string) bool {
	if pattern == "" {
		return false
	}
	anchored := strings.HasSuffix(pattern, "$")
	if anchored {
		pattern = strings.TrimSuffix(pattern, "$")
	}
	if !strings.Contains(pattern, "*") && !anchored {
		return strings.HasPrefix(path, pattern)
	}
	parts := strings.Split(pattern, "*")
	if !strings.HasPrefix(path, parts[0]) {
		return false
	}
	rest := path[len(parts[0]):]
	for i := 1; i < len(parts); i++ {
		part := parts[i]
		if part == "" {
			continue
		}
		idx := strings.Index(rest, part)
		if idx < 0 {
			return false
		}
		rest = rest[idx+len(part):]
	}
	if anchored {
		return rest == ""
	}
	return true
}

// RobotsCandidates 返回 robots.txt 的候选地址。
//
// RFC 9309 规定 robots.txt 位于 authority 根目录；但把站点挂在子目录的部署
// （example.com/blog/）经常只在子目录放一份。两个都试，先根后子目录。
func RobotsCandidates(baseURL string) []string {
	u, err := url.Parse(baseURL)
	if err != nil {
		return []string{strings.TrimRight(baseURL, "/") + "/robots.txt"}
	}
	root := u.Scheme + "://" + u.Host + "/robots.txt"
	sub := strings.TrimRight(baseURL, "/") + "/robots.txt"
	if sub == root {
		return []string{root}
	}
	return []string{root, sub}
}
