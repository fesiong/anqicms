package provider

import (
	"bytes"
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"kandaoni.com/anqicms/config"
)

// TestSelfAiTranslateDeepSeekUsesCompatibleEndpoint 证明翻译链路真正走到了
// DeepSeek 的 OpenAI 兼容接口，而不是只把配置值存下来。
func TestSelfAiTranslateDeepSeekUsesCompatibleEndpoint(t *testing.T) {
	var gotModel, gotBody string
	srv := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		gotBody = string(body)
		var req struct {
			Model string `json:"model"`
		}
		_ = json.Unmarshal(body, &req)
		gotModel = req.Model
		rw.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(rw, `{"choices":[{"message":{"role":"assistant","content":"Hello"}}],"usage":{"total_tokens":3}}`)
	}))
	defer srv.Close()

	w := &Website{AiGenerateConfig: &config.AiGenerateConfig{
		AiEngine:    config.AiEngineDeepSeek,
		OpenAiApi:   srv.URL,
		OpenAIModel: "deepseek-flash",
		OpenAIKeys:  []config.OpenAIKey{{Key: "sk-test"}},
	}}
	got, err := w.SelfAiTranslate("你好", "en")
	if err != nil {
		t.Fatalf("DeepSeek 翻译不应报错: %v", err)
	}
	if got != "Hello" {
		t.Fatalf("翻译结果 = %q, 期望 Hello", got)
	}
	if gotModel != "deepseek-flash" {
		t.Fatalf("model = %q, 期望 deepseek-flash", gotModel)
	}
	if !strings.Contains(gotBody, "翻译成") {
		t.Fatalf("提示词没有送到模型: %q", gotBody)
	}
}

// TestSelfAiTranslateRejectsUnknownEngine 是负向对照：证明上面的测试
// 不是"任何引擎都无条件返回成功"，而是确实按 AiEngine 分派。
func TestSelfAiTranslateRejectsUnknownEngine(t *testing.T) {
	w := &Website{AiGenerateConfig: &config.AiGenerateConfig{AiEngine: "unknown"}}
	if _, err := w.SelfAiTranslate("你好", "en"); err == nil {
		t.Fatal("未知引擎必须报错，否则 DeepSeek 用例的通过没有意义")
	}
}

// TestNonOfficialEngineForTargetRefusesOfficialFallback 覆盖多语言同步场景：
// 主站引擎是默认值，但目标语言子站选了非官方引擎时，也不能悄悄回退到官方接口。
func TestNonOfficialEngineForTargetRefusesOfficialFallback(t *testing.T) {
	mainSite := &Website{
		Id: 9101,
		MultiLanguage: &config.PluginMultiLangConfig{
			Open: true,
			SubSites: []config.MultiLangSite{
				{Id: 9102, Language: "en"},
				{Id: 9103, Language: "ja"},
			},
		},
	}
	subWithAI := &Website{Id: 9102, PluginTranslate: &config.PluginTranslateConfig{Engine: config.TranslateEngineAi}}
	subDefault := &Website{Id: 9103, PluginTranslate: &config.PluginTranslateConfig{Engine: config.TranslateEngineDefault}}

	prevMain, hadMain := websites.Get(mainSite.Id)
	prevAI, hadAI := websites.Get(subWithAI.Id)
	prevDefault, hadDefault := websites.Get(subDefault.Id)
	websites.Set(mainSite)
	websites.Set(subWithAI)
	websites.Set(subDefault)
	t.Cleanup(func() {
		if hadMain {
			websites.Set(prevMain)
		} else {
			websites.Delete(mainSite.Id)
		}
		if hadAI {
			websites.Set(prevAI)
		} else {
			websites.Delete(subWithAI.Id)
		}
		if hadDefault {
			websites.Set(prevDefault)
		} else {
			websites.Delete(subDefault.Id)
		}
	})

	if !mainSite.nonOfficialEngineForTarget("en") {
		t.Fatal("目标语言子站选了 AI，必须拒绝官方回退")
	}
	if !mainSite.nonOfficialEngineForTarget("EN") {
		t.Fatal("语言码大小写不应绕过守卫")
	}
	if mainSite.nonOfficialEngineForTarget("ja") {
		t.Fatal("默认引擎的子站不应触发守卫")
	}
	if mainSite.nonOfficialEngineForTarget("fr") {
		t.Fatal("未配置的语言不应触发守卫")
	}

	// 负向对照：把子站改回默认后，同一检查必须放行。
	subWithAI.PluginTranslate.Engine = config.TranslateEngineDefault
	if mainSite.nonOfficialEngineForTarget("en") {
		t.Fatal("负向对照未变红：子站已无非官方引擎却仍拒绝官方")
	}
}

func TestRequireOfficialTranslate(t *testing.T) {
	cases := []struct {
		name    string
		engine  string
		wantErr bool
	}{
		{name: "default allows official", engine: config.TranslateEngineDefault, wantErr: false},
		{name: "ai refuses official", engine: config.TranslateEngineAi, wantErr: true},
		{name: "baidu refuses official", engine: config.TranslateEngineBaidu, wantErr: true},
		{name: "deepl refuses official", engine: config.TranslateEngineDeepl, wantErr: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w := &Website{PluginTranslate: &config.PluginTranslateConfig{Engine: tc.engine}}
			err := w.requireOfficialTranslate()
			if (err != nil) != tc.wantErr {
				t.Fatalf("engine=%q err=%v, wantErr=%v", tc.engine, err, tc.wantErr)
			}
		})
	}
	// 配置还没加载完时也 fail closed，不能因为 nil 就静默走官方接口。
	if err := (&Website{}).requireOfficialTranslate(); err == nil {
		t.Fatal("PluginTranslate 为 nil 时不应放行官方接口")
	}
}

// TestOfficialTranslateEndpointsAreGuarded 用 AST 断言两个官方调用点都被守卫覆盖，
// 并做负向对照：把守卫删掉后同一检查必须变红。
func TestOfficialTranslateEndpointsAreGuarded(t *testing.T) {
	src, err := os.ReadFile("anqi.go")
	if err != nil {
		t.Fatal(err)
	}

	check := func(fileSrc []byte) error {
		f, err := parser.ParseFile(token.NewFileSet(), "anqi.go", fileSrc, 0)
		if err != nil {
			return err
		}
		found := 0
		for _, decl := range f.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Body == nil {
				continue
			}
			if fn.Name.Name != "AnqiTranslateString" && fn.Name.Name != "AnqiTranslateHtml" {
				continue
			}
			required := map[string]bool{
				"requireOfficialTranslate":   false,
				"nonOfficialEngineForTarget": false,
			}
			ast.Inspect(fn.Body, func(n ast.Node) bool {
				call, ok := n.(*ast.CallExpr)
				if !ok {
					return true
				}
				sel, ok := call.Fun.(*ast.SelectorExpr)
				if ok {
					if _, wanted := required[sel.Sel.Name]; wanted {
						required[sel.Sel.Name] = true
					}
				}
				return true
			})
			for name, present := range required {
				if !present {
					return fmt.Errorf("%s 缺少 %s 守卫", fn.Name.Name, name)
				}
			}
			found++
		}
		if found != 2 {
			return fmt.Errorf("守卫覆盖的函数数 = %d, 期望 2", found)
		}
		return nil
	}

	if err := check(src); err != nil {
		t.Fatal(err)
	}
	broken := bytes.ReplaceAll(src, []byte("w.requireOfficialTranslate()"), []byte("w.placeholder()"))
	broken = bytes.ReplaceAll(broken, []byte("w.nonOfficialEngineForTarget(req.ToLanguage)"), []byte("w.placeholder()"))
	if err := check(broken); err == nil {
		t.Fatal("负向对照未变红：删掉守卫后检查仍通过")
	}
}
