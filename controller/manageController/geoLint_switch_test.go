package manageController

import (
	"go/ast"
	"go/printer"
	"go/token"
	"strings"
	"testing"

	"kandaoni.com/anqicms/config"
)

// TestShouldLintArchiveGeoGate 锁住「站点开关默认关闭」的行为。
// 反向对照：把 GeoLintOpen == 1 改成 != 1（或删掉），第一条用例立刻变红。
func TestShouldLintArchiveGeoGate(t *testing.T) {
	cases := []struct {
		name    string
		content *config.ContentConfig
		draft   bool
		body    string
		want    bool
	}{
		{"nil content defaults off", nil, false, "<p>正文内容</p>", false},
		{"zero value defaults off", &config.ContentConfig{}, false, "<p>正文内容</p>", false},
		{"enabled", &config.ContentConfig{GeoLintOpen: 1}, false, "<p>正文内容</p>", true},
		{"draft skipped even when enabled", &config.ContentConfig{GeoLintOpen: 1}, true, "<p>正文内容</p>", false},
		{"blank body skipped", &config.ContentConfig{GeoLintOpen: 1}, false, "   ", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := shouldLintArchiveGeo(tc.content, tc.draft, tc.body); got != tc.want {
				t.Fatalf("shouldLintArchiveGeo() = %v, want %v", got, tc.want)
			}
		})
	}
}

// TestSettingContentFormPersistsGeoLintOpen 防止「schema 有字段、保存被吞」。
// 反向对照：删掉白名单那一行赋值，测试立刻变红。
func TestSettingContentFormPersistsGeoLintOpen(t *testing.T) {
	fn := mustFindFunc(t, "setting.go", "SettingContentForm")
	var assignPos, savePos token.Pos
	ast.Inspect(fn, func(n ast.Node) bool {
		switch node := n.(type) {
		case *ast.CallExpr:
			if exprString(node.Fun) == "currentSite.SaveSettingValue" {
				savePos = node.Pos()
			}
		case *ast.AssignStmt:
			for _, lhs := range node.Lhs {
				if exprString(lhs) != "currentSite.Content.GeoLintOpen" {
					continue
				}
				for _, rhs := range node.Rhs {
					if exprString(rhs) == "req.GeoLintOpen" {
						assignPos = node.Pos()
					}
				}
			}
		}
		return true
	})
	if assignPos == 0 {
		t.Fatal("SettingContentForm 白名单缺少 currentSite.Content.GeoLintOpen = req.GeoLintOpen，前端开关会被吞")
	}
	if savePos == 0 || assignPos > savePos {
		t.Fatal("GeoLintOpen 白名单赋值必须发生在 SaveSettingValue 之前")
	}
}

// TestArchiveDetailFormGatesGeoLint 锁住保存链路的接线：lint 调用必须受站点开关门控。
// 反向对照：把 if shouldLintArchiveGeo(...) 去掉或换成恒真条件，测试立刻变红。
func TestArchiveDetailFormGatesGeoLint(t *testing.T) {
	fn := mustFindFunc(t, "archive.go", "ArchiveDetailForm")
	var gated, hasResponse bool
	ast.Inspect(fn, func(n ast.Node) bool {
		switch node := n.(type) {
		case *ast.IfStmt:
			if !strings.Contains(exprNodeString(node.Cond), "shouldLintArchiveGeo(") {
				return true
			}
			ast.Inspect(node.Body, func(inner ast.Node) bool {
				if call, ok := inner.(*ast.CallExpr); ok &&
					exprString(call.Fun) == "currentSite.LintArchiveGeoForEditor" {
					gated = true
				}
				return true
			})
		case *ast.CompositeLit:
			for _, elt := range node.Elts {
				kv, ok := elt.(*ast.KeyValueExpr)
				if !ok {
					continue
				}
				if basic, ok := kv.Key.(*ast.BasicLit); ok && basic.Value == `"geo_warnings"` {
					hasResponse = true
				}
			}
		}
		return true
	})
	if !gated {
		t.Fatal("LintArchiveGeoForEditor 必须位于 shouldLintArchiveGeo 条件内，否则站点开关不生效")
	}
	if !hasResponse {
		t.Fatal("ArchiveDetailForm 响应缺少 geo_warnings")
	}
}

func exprNodeString(expr ast.Expr) string {
	var sb strings.Builder
	if err := printer.Fprint(&sb, token.NewFileSet(), expr); err != nil {
		return ""
	}
	return sb.String()
}
