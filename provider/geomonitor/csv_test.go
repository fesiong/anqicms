package geomonitor

import "testing"

func TestSanitizeCSVCellPrefixesDangerousLeading(t *testing.T) {
	cases := map[string]string{
		"=cmd|' /C calc'": "'=cmd|' /C calc'",
		"+1-1":            "'+1-1",
		"-123":            "'-123",
		"@me":             "'@me",
		"\tcell":          "'\tcell",
		"\rcell":          "'\rcell",
	}
	for in, want := range cases {
		if got := SanitizeCSVCell(in); got != want {
			t.Errorf("SanitizeCSVCell(%q) = %q, want %q", in, got, want)
		}
	}
}

// 反向对照：普通首字符不应被加前缀；空串原样返回。
func TestSanitizeCSVCellLeavesNormalCells(t *testing.T) {
	normal := []string{"普通文本", "123", "a+b", "  space", "https://example.com", "豆包"}
	for _, s := range normal {
		if got := SanitizeCSVCell(s); got != s {
			t.Errorf("普通单元格 %q 被错误加前缀：%q", s, got)
		}
	}
	if SanitizeCSVCell("") != "" {
		t.Error("空串应原样返回")
	}
}
