package provider

import (
	"bytes"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"sync"
	"testing"

	"gorm.io/gorm"
	"kandaoni.com/anqicms/config"
)

func prewarmTestWebsite(routeType, mainLang string, showMainDir bool) *Website {
	return &Website{
		System: &config.SystemConfig{
			BaseUrl:  "https://example.com",
			Language: mainLang,
		},
		MultiLanguage: &config.PluginMultiLangConfig{
			Open:        true,
			SiteType:    config.MultiLangSiteTypeSingle,
			Type:        routeType,
			ShowMainDir: showMainDir,
		},
		DB: &gorm.DB{},
	}
}

// TestPrewarmUsesSharedTranslationCache 是源码级护栏：
// 预缓存必须走实时翻译的同一个入口，否则「提前缓存」和「首次访问」会产出不同结果。
func TestPrewarmUsesSharedTranslationCache(t *testing.T) {
	const filename = "multiLangCachePrewarm.go"
	src, err := os.ReadFile(filename)
	if err != nil {
		t.Fatal(err)
	}

	check := func(data []byte) error {
		file, err := parser.ParseFile(token.NewFileSet(), filename, data, 0)
		if err != nil {
			return err
		}
		for _, decl := range file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Name.Name != "Run" || fn.Body == nil {
				continue
			}
			calls := make(map[string]bool)
			idents := make(map[string]bool)
			ast.Inspect(fn.Body, func(n ast.Node) bool {
				if id, ok := n.(*ast.Ident); ok {
					idents[id.Name] = true
				}
				call, ok := n.(*ast.CallExpr)
				if !ok {
					return true
				}
				sel, ok := call.Fun.(*ast.SelectorExpr)
				if ok {
					calls[sel.Sel.Name] = true
				}
				return true
			})
			if !calls["GetOrSetMultiLangCache"] {
				return errors.New("Run 未调用共享翻译缓存入口")
			}
			// 预缓存是管理员显式发起的重试，必须带绕过冷却的内部参数：
			// 少了它，上次翻译失败的页面会直接以冷却错误记失败、任务显示“跑完”。
			if !idents["multiLangPrewarmBypassParam"] {
				return errors.New("Run 未传 multiLangPrewarmBypassParam，预缓存会卡在上次失败的冷却期")
			}
			if calls["AnqiTranslateHtml"] || calls["TranslateHtml"] {
				return errors.New("Run 不应自己实现翻译调用")
			}
			return nil
		}
		return errors.New("未找到 Run")
	}

	if err := check(src); err != nil {
		t.Fatal(err)
	}
	// 反向对照 A：把共享入口换成别的调用，护栏必须变红。
	broken := bytes.ReplaceAll(src, []byte("site.GetOrSetMultiLangCache("), []byte("site.noopCache("))
	if err := check(broken); err == nil {
		t.Fatal("反向对照未变红：护栏没有真正校验共享入口")
	}
	// 反向对照 B：删掉绕过冷却的参数，护栏同样必须变红。
	broken = bytes.ReplaceAll(src, []byte("params[multiLangPrewarmBypassParam] = \"1\""), nil)
	if err := check(broken); err == nil {
		t.Fatal("反向对照未变红：护栏没有校验预缓存绕过冷却")
	}
}

func TestNormalizePrewarmUri(t *testing.T) {
	tests := []struct {
		name        string
		routeType   string
		mainLang    string
		showMainDir bool
		link        string
		want        string
	}{
		{
			name:      "domain mode strips host and lang query",
			routeType: config.MultiLangTypeDomain,
			mainLang:  "zh-cn",
			link:      "https://example.com/news/1.html?lang=en&page=1",
			want:      "/news/1.html?page=1",
		},
		{
			name:        "directory mode strips main language dir",
			routeType:   config.MultiLangTypeDirectory,
			mainLang:    "zh-cn",
			showMainDir: true,
			link:        "https://example.com/zh-cn/news/1.html",
			want:        "/news/1.html",
		},
		{
			name:        "directory mode home with main language dir",
			routeType:   config.MultiLangTypeDirectory,
			mainLang:    "en",
			showMainDir: true,
			link:        "https://example.com/en/",
			want:        "/",
		},
		{
			name:      "directory mode without main dir keeps path",
			routeType: config.MultiLangTypeDirectory,
			mainLang:  "zh-cn",
			link:      "https://example.com/news/1.html",
			want:      "/news/1.html",
		},
		{
			name:      "same link mode keeps other query args",
			routeType: config.MultiLangTypeSame,
			mainLang:  "zh-cn",
			link:      "https://example.com/news/1.html?lang=en&x=1",
			want:      "/news/1.html?x=1",
		},
		{
			// 反向对照：主语言写错时不应误剥目录，证明剥离逻辑真的按语言名判断。
			name:        "negative: wrong main lang does not strip",
			routeType:   config.MultiLangTypeDirectory,
			mainLang:    "en",
			showMainDir: true,
			link:        "https://example.com/zh-cn/news/1.html",
			want:        "/zh-cn/news/1.html",
		},
		{
			name:      "negative: external link is skipped",
			routeType: config.MultiLangTypeDomain,
			mainLang:  "zh-cn",
			link:      "https://other.example/news/1.html",
			want:      "",
		},
		{
			name:      "negative: empty link is skipped",
			routeType: config.MultiLangTypeDomain,
			mainLang:  "zh-cn",
			link:      "  ",
			want:      "",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := prewarmTestWebsite(tt.routeType, tt.mainLang, tt.showMainDir)
			if got := normalizePrewarmUri(tt.link, w); got != tt.want {
				t.Fatalf("normalizePrewarmUri(%q) = %q, want %q", tt.link, got, tt.want)
			}
		})
	}
}

func TestPrewarmStatusSnapshotIsCopy(t *testing.T) {
	status := &MultiLangCachePrewarmStatus{Errors: []string{"original"}}
	snapshot := status.Snapshot()
	snapshot.Errors[0] = "mutated"

	if status.Errors[0] != "original" {
		t.Fatal("snapshot 暴露了内部错误切片，HTTP 读会与任务写竞争")
	}

	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			status.addError(fmt.Sprintf("/page/%d", i), fmt.Errorf("boom"))
		}(i)
	}
	wg.Wait()

	snapshot = status.Snapshot()
	if snapshot.ErrorCount != 20 || len(snapshot.Errors) != 20 {
		t.Fatalf("并发写入后错误计数不符：count=%d len=%d", snapshot.ErrorCount, len(snapshot.Errors))
	}
}

func TestNewMultiLangCachePrewarmRejectsInvalidRequest(t *testing.T) {
	w := prewarmTestWebsite(config.MultiLangTypeDomain, "zh-cn", false)

	// 非「仅主站」模式必须拒绝，而不是悄悄按主站翻译。
	w.MultiLanguage.SiteType = config.MultiLangSiteTypeMulti
	if _, err := w.NewMultiLangCachePrewarm("en", false); err == nil {
		t.Fatal("多站点模式不应允许页面预缓存")
	}

	// 目标语言未配置必须拒绝。
	w.MultiLanguage.SiteType = config.MultiLangSiteTypeSingle
	if _, err := w.NewMultiLangCachePrewarm("en", false); err == nil {
		t.Fatal("未配置的语言不应允许预缓存")
	}

	// 主站语言本身不需要翻译缓存。
	w.MultiLanguage.SubSites = []config.MultiLangSite{{Language: "en"}}
	if _, err := w.NewMultiLangCachePrewarm("zh-cn", false); err == nil {
		t.Fatal("主站语言不应允许预缓存")
	}
}

// TestPrewarmArchiveColumnsCoverUrlDeps 守住归档枚举的取列清单。
//
// GetUrl(PatternArchive) 会读 title/created_time/place_id 等列：少取一列不会报错，
// 只会算出错误的 URI（时间型伪静态落到 1970、空别名在标题为空时被回写），
// 预缓存“跑完”了而真实页面仍未命中。所以这里把依赖列写成断言。
func TestPrewarmArchiveColumnsCoverUrlDeps(t *testing.T) {
	required := []string{
		"id", "created_time", "title", "url_token",
		"module_id", "category_id", "place_id", "fixed_link",
	}
	check := func(columns []string) error {
		got := make(map[string]bool, len(columns))
		for _, column := range columns {
			got[column] = true
		}
		for _, column := range required {
			if !got[column] {
				return fmt.Errorf("缺少归档列 %q：GetUrl 无法算出正确的链接", column)
			}
		}
		return nil
	}

	if err := check(prewarmArchiveColumns); err != nil {
		t.Fatal(err)
	}
	// 反向对照：砍掉 created_time 后同一检查必须变红。
	broken := make([]string, 0, len(prewarmArchiveColumns))
	for _, column := range prewarmArchiveColumns {
		if column != "created_time" {
			broken = append(broken, column)
		}
	}
	if err := check(broken); err == nil {
		t.Fatal("负向对照未变红：删掉 created_time 后检查仍通过")
	}
}
