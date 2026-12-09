package provider

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"kandaoni.com/anqicms/config"
)

// fakeOpenAIServer 模拟 OpenAI 兼容端点，同时检查调用确实带了 key 和用户填写的模型。
func fakeOpenAIServer(t *testing.T, content string, calls *int32) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(calls, 1)
		if r.Header.Get("Authorization") == "" {
			t.Errorf("试调请求缺少 Authorization 头")
		}
		body, _ := io.ReadAll(r.Body)
		var req struct {
			Model string `json:"model"`
		}
		_ = json.Unmarshal(body, &req)
		if req.Model != "test-model" {
			t.Errorf("model = %q, want test-model", req.Model)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w, `{"choices":[{"message":{"role":"assistant","content":%q}}],"usage":{"total_tokens":5}}`, content)
	}))
}

func configTestAiConfig(baseURL string) config.AiGenerateConfig {
	return config.AiGenerateConfig{
		AiEngine:    config.AiEngineDeepSeek,
		OpenAiApi:   baseURL,
		OpenAIModel: "test-model",
		OpenAIKeys:  []config.OpenAIKey{{Key: "sk-test"}},
	}
}

func TestConfigTestAiGenerate(t *testing.T) {
	t.Setenv("HTTP_PROXY", "")
	var calls int32
	srv := fakeOpenAIServer(t, "OK", &calls)
	defer srv.Close()

	got, err := TestAiGenerateConfig(configTestAiConfig(srv.URL))
	if err != nil {
		t.Fatalf("TestAiGenerateConfig 返回错误: %v", err)
	}
	if got != "OK" {
		t.Fatalf("返回 %q, want OK", got)
	}
	// 试调只发一次：不能走正式翻译的 10 次重试路径。
	if atomic.LoadInt32(&calls) != 1 {
		t.Fatalf("请求次数 = %d, want 1", calls)
	}
}

// 反向对照：坏 key（401）必须让试调变红，否则按钮永远显示「测试通过」。
func TestConfigTestAiGenerateRejectsBadKey(t *testing.T) {
	t.Setenv("HTTP_PROXY", "")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":{"message":"invalid api key","type":"invalid_request_error"}}`))
	}))
	defer srv.Close()

	cfg := configTestAiConfig(srv.URL)
	cfg.ApiValid = false // 试调不应因旧的 ApiValid 标记拒绝请求
	if _, err := TestAiGenerateConfig(cfg); err == nil {
		t.Fatal("401 应返回错误，实际被当作成功")
	}
}

func TestConfigTestDeepSeekDefaults(t *testing.T) {
	cfg := normalizeAiConfigForTest(config.AiGenerateConfig{AiEngine: config.AiEngineDeepSeek})
	if cfg.OpenAiApi != "https://api.deepseek.com" || cfg.OpenAIModel != "deepseek-flash" {
		t.Fatalf("未填地址时应补默认值，得到 %q / %q", cfg.OpenAiApi, cfg.OpenAIModel)
	}
	// 反向对照：用户显式填写的地址和模型不能被默认值覆盖。
	custom := normalizeAiConfigForTest(config.AiGenerateConfig{
		AiEngine:    config.AiEngineDeepSeek,
		OpenAiApi:   "https://custom.example/v1",
		OpenAIModel: "custom-model",
	})
	if custom.OpenAiApi != "https://custom.example/v1" || custom.OpenAIModel != "custom-model" {
		t.Fatalf("显式填写的值被覆盖: %q / %q", custom.OpenAiApi, custom.OpenAIModel)
	}
}

func TestConfigTestAiGenerateMissingFields(t *testing.T) {
	if _, err := TestAiGenerateConfig(config.AiGenerateConfig{AiEngine: config.AiEngineDeepSeek}); err == nil {
		t.Fatal("没有 API Key 应报错")
	}
	if _, err := TestAiGenerateConfig(config.AiGenerateConfig{}); err == nil {
		t.Fatal("官方接口应提示无需测试")
	}
}

func TestConfigTestTranslateAI(t *testing.T) {
	t.Setenv("HTTP_PROXY", "")
	var calls int32
	srv := fakeOpenAIServer(t, "Hello, world", &calls)
	defer srv.Close()

	aiCfg := configTestAiConfig(srv.URL)
	got, err := TestTranslateConfig(config.PluginTranslateConfig{Engine: config.TranslateEngineAi}, &aiCfg)
	if err != nil {
		t.Fatalf("TestTranslateConfig 返回错误: %v", err)
	}
	if got != "Hello, world" {
		t.Fatalf("返回 %q, want Hello, world", got)
	}
	if atomic.LoadInt32(&calls) != 1 {
		t.Fatalf("请求次数 = %d, want 1（不应查缓存或重试）", calls)
	}
}

func TestConfigTestTranslateMissingFields(t *testing.T) {
	cases := []struct {
		name string
		cfg  config.PluginTranslateConfig
	}{
		{"baidu", config.PluginTranslateConfig{Engine: config.TranslateEngineBaidu}},
		{"youdao", config.PluginTranslateConfig{Engine: config.TranslateEngineYoudao}},
		{"deepl", config.PluginTranslateConfig{Engine: config.TranslateEngineDeepl}},
		{"official", config.PluginTranslateConfig{}},
	}
	for _, tc := range cases {
		if _, err := TestTranslateConfig(tc.cfg, nil); err == nil {
			t.Errorf("%s 缺少密钥时应报错", tc.name)
		}
	}
	if _, err := TestTranslateConfig(config.PluginTranslateConfig{Engine: config.TranslateEngineAi}, nil); err == nil {
		t.Error("AI 引擎缺少 AI 配置时应报错")
	}
}
