package provider

import (
	"errors"
	"strings"
	"time"

	"kandaoni.com/anqicms/config"
)

const (
	// 配置试调的超时。正式调用可能生成长文，沿用无超时；试调只发一句短请求。
	configTestTimeout  = 20 * time.Second
	configTestText     = "你好，世界"
	aiConfigTestPrompt = "请只回复 OK 两个字符，不要输出任何其他内容。"
)

// firstUsableKey 优先取未标记失效的 key；全都标记失效时仍取第一个，
// 因为「测试连接」的用途就是验证填写的 key 是否已经可用。
func firstUsableKey(keys []config.OpenAIKey) string {
	for _, key := range keys {
		if k := strings.TrimSpace(key.Key); k != "" && !key.Invalid {
			return k
		}
	}
	for _, key := range keys {
		if k := strings.TrimSpace(key.Key); k != "" {
			return k
		}
	}
	return ""
}

// TestAiGenerateConfig 用传入的配置发一次最小请求，验证 AI 接口是否可用。
//
// 刻意不读取 Website：测试的是表单当前填写的值（可能尚未保存），
// 且不能把测试失败的 key 标记成 invalid、不能污染站点运行时对象。
func TestAiGenerateConfig(cfg config.AiGenerateConfig) (string, error) {
	return testAiGenerateConfigWithPrompt(cfg, aiConfigTestPrompt)
}

// normalizeAiConfigForTest 与 SaveAiGenerateSetting 的默认填充保持一致：
// 用户只填了 DeepSeek 的 key 而未填地址/模型时，不能把请求发到 OpenAI 默认端点。
func normalizeAiConfigForTest(cfg config.AiGenerateConfig) config.AiGenerateConfig {
	if cfg.AiEngine == config.AiEngineDeepSeek && cfg.OpenAiApi == "" {
		cfg.OpenAiApi = "https://api.deepseek.com"
		cfg.OpenAIModel = "deepseek-flash"
	}
	return cfg
}

func testAiGenerateConfigWithPrompt(cfg config.AiGenerateConfig, prompt string) (string, error) {
	cfg = normalizeAiConfigForTest(cfg)
	switch cfg.AiEngine {
	case config.AiEngineOpenAI, config.AiEngineDeepSeek:
		key := firstUsableKey(cfg.OpenAIKeys)
		if key == "" {
			return "", errors.New("请至少填写一个 API Key")
		}
		// 不看 ApiValid：该标记正是「测试连接」要验证的旧状态，
		// 否则换了新地址后永远无法测试。
		result, err := openAIChatCompletion(cfg, key, prompt, configTestTimeout)
		if err != nil {
			return "", err
		}
		content := strings.TrimSpace(result.Content)
		if content == "" {
			return "", errors.New("接口返回空内容，请检查接口地址与模型名称")
		}
		return content, nil
	case config.AiEngineSpark:
		if cfg.Spark.Version == "" || cfg.Spark.AppID == "" || cfg.Spark.APISecret == "" || cfg.Spark.APIKey == "" {
			return "", errors.New("请完整填写讯飞星火的 Version / APPID / APISecret / APIKey")
		}
		content, err := GetSparkResponse(cfg.Spark, prompt)
		if err != nil {
			return "", err
		}
		content = strings.TrimSpace(content)
		if content == "" {
			return "", errors.New("接口返回空内容，请检查讯飞星火配置")
		}
		return content, nil
	default:
		return "", errors.New("当前选择的是安企官方接口，无需测试；请先选择第三方引擎")
	}
}

// TestTranslateConfig 用传入的翻译配置试译一句短文本。
//
// 与 TranslateText/TranslateTexts 刻意分开：那两条路径会先查 translate_text_logs
// 缓存、失败后重试 10 次（最长 55 秒）、成功后写回缓存。配置试调必须真实发一次
// 请求，否则旧译文命中缓存会让错误配置显示「测试通过」。
// aiCfg 仅在翻译引擎选 AI 时需要，由调用方传入，不在此处读取站点状态。
func TestTranslateConfig(cfg config.PluginTranslateConfig, aiCfg *config.AiGenerateConfig) (string, error) {
	switch cfg.Engine {
	case config.TranslateEngineBaidu:
		if cfg.BaiduAppId == "" || cfg.BaiduAppSecret == "" {
			return "", errors.New("请填写百度翻译的 APPID 和 AppSecret")
		}
		return NewBaiduTranslate(cfg.BaiduAppId, cfg.BaiduAppSecret).Translate(configTestText, "zh-CN", "en")
	case config.TranslateEngineYoudao:
		if cfg.YoudaoAppKey == "" || cfg.YoudaoAppSecret == "" {
			return "", errors.New("请填写有道翻译的 AppKey 和 AppSecret")
		}
		return NewYoudaoTranslate(cfg.YoudaoAppKey, cfg.YoudaoAppSecret).Translate(configTestText, "zh-CN", "en")
	case config.TranslateEngineDeepl:
		if cfg.DeeplAuthKey == "" {
			return "", errors.New("请填写 DeepL 的 Auth Key")
		}
		// 这里不传 glossaryID：GetGlossaries 返回的是列表 JSON，不是单个 ID。
		content, _, err := NewDeepl(cfg.DeeplAuthKey).Translate(configTestText, "zh", "en", "")
		return content, err
	case config.TranslateEngineAi:
		if aiCfg == nil {
			return "", errors.New("未读取到 AI 接口配置，请先在「AI 接口配置」中填写并保存")
		}
		prompt := "请将下列文字翻译成英文(en)，请直接返回翻译结果，不要返回任何其他额外的内容：\n" + configTestText
		return testAiGenerateConfigWithPrompt(*aiCfg, prompt)
	default:
		return "", errors.New("当前使用安企官方翻译接口，无需测试")
	}
}
