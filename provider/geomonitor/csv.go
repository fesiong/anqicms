package geomonitor

// sanitizeLeadingRunes 为 CSV 公式注入防护的危险首字符：= + - @ 制表符 / 回车。
var sanitizeLeadingRunes = []rune{'=', '+', '-', '@', '\t', '\r'}

// SanitizeCSVCell 对以 = + - @ 或制表符 / 回车开头的单元格前置单引号，防止 CSV 公式注入。
// 其余原样返回。
func SanitizeCSVCell(s string) string {
	if s == "" {
		return s
	}
	r := []rune(s)[0]
	for _, bad := range sanitizeLeadingRunes {
		if r == bad {
			return "'" + s
		}
	}
	return s
}
