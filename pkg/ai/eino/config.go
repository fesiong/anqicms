package eino

import (
	"context"
	"errors"
	"sync"

	einoOpenAI "github.com/cloudwego/eino-ext/components/model/openai"
	"github.com/cloudwego/eino/schema"
	"kandaoni.com/anqicms/config"
)

type Configs struct {
	Configs   []*Config `json:"configs"`
	LastModel string    `json:"last_model"`
	Mcp       McpConfig `json:"mcp"`
}

// McpConfig 控制本站点 MCP 端点的启用与鉴权。
// 存储于 ai_setting (provider.AiSettingKey)，通过 SettingAiForm 配置。
type McpConfig struct {
	Enabled        bool     `json:"enabled"`         // 是否启用 MCP 对外端点
	Token          string   `json:"token"`           // 鉴权 Bearer token，空则禁用
	ExposedTools   []string `json:"exposed_tools"`   // 旧版能力名白名单（C 阶段），按意图底层能力命中过滤；空则暴露全部
	ExposedIntents []string `json:"exposed_intents"` // 意图级白名单：意图名 / 能力域名(content 等) / "*"；非空时未知意图默认拒绝
	ToolListMode   string   `json:"tool_list_mode"`  // ""=完整 schema；"summary"=tools/list 仅返回轻量 schema，降低 token
	// EnableSetScope 是否开放 mcp_set_scope（两阶段能力域裁剪）。**默认 false。**
	//
	// 2026-10-07 新增，默认关闭：mcp_set_scope 的 scope 是**进程级全局**的，
	// 一个客户端调用会让所有并发客户端的 tools/list 一起收窄，且新会话恢复不了
	// （须重启服务）。在改成会话级之前不对外暴露。
	// 详见 pkg/mcp/intent/mcp.go 的 registerMeta 注释。
	EnableSetScope bool `json:"enable_set_scope"`
	RateLimit      int  `json:"rate_limit"` // 每分钟调用上限，0 不限

	// InvokeAdminId 是「通用 REST 调用」（api_invoke 意图）使用的管理员身份。
	// 为 0 时该能力不可用 —— 这是有意的安全设计：MCP/AI 通道无法从请求里推导出操作者，
	// 若隐式回落到超级管理员（AdminPermission 对 adminId==1 直接放行）等于发放万能钥匙。
	// 请显式指定一个权限受控的专用管理员账号。
	InvokeAdminId uint `json:"invoke_admin_id"`

	// ApiExposure 控制「通用 REST 调用」能触达哪些后台端点（G4 白名单）。
	// 这是意图白名单之下的第二道闸门：即使 api_* 意图被显式开放，
	// 具体端点仍需通过这里的策略才能被调用。零值配置 = 全部拒绝（fail closed）。
	ApiExposure ApiExposureConfig `json:"api_exposure"`
}

// ApiExposureConfig 是通用 REST 调用的开放范围策略。
//
// 为什么需要它：api_invoke 能力等价 shell —— 能列出并执行任意后台端点。
// 意图级开关（ExposedIntents）只决定"要不要开放这类能力"，
// 而这里决定"开放到什么程度"，两者是不同粒度。
//
// 判定顺序（全部 fail closed，任一不通过即拒绝）：
//  1. 内置硬规则（凭证类端点、未修复鉴权缺陷的模块、管理员变更的写操作）—— 不可配置；
//  2. DenyNS / DenyEndpoints —— 显式黑名单；
//  3. AllowNS —— 非空则为白名单，不在其内即拒绝；
//  4. Mode 与端点风险等级匹配。
type ApiExposureConfig struct {
	// Mode 决定允许的风险等级：
	//   ""|"off"        —— 关闭（默认，零值即关闭）
	//   "read"          —— 仅只读端点（推荐的起步配置）
	//   "read_write"    —— 读 + 写，仍拒绝 destructive
	//   "all"           —— 含 destructive（删除类），仅在明确需要时开启
	Mode string `json:"mode"`

	// AllowNS 命名空间白名单，前缀匹配：填 "archive" 命中 archive/...，
	// 填 "plugin/keyword" 只命中该插件。留空表示不按命名空间限制（仍受 Mode 约束）。
	AllowNS []string `json:"allow_ns"`

	// DenyNS 命名空间黑名单，前缀匹配，优先级高于 AllowNS。
	DenyNS []string `json:"deny_ns"`

	// DenyEndpoints 端点黑名单，格式 "METHOD /path"（METHOD 可省略表示所有方法），
	// 路径允许省略 /system/api 前缀。优先级最高（硬规则之外）。
	DenyEndpoints []string `json:"deny_endpoints"`
}

// Config holds the configuration for Eino AI integration.
type Config struct {
	APIKey          string  `json:"api_key"`
	Model           string  `json:"model"`
	BaseURL         string  `json:"base_url"`
	MaxTokens       int     `json:"max_tokens"`
	EnableReasoning bool    `json:"enable_reasoning"`
	Temperature     float64 `json:"temperature"`
	TimeoutSeconds  int     `json:"timeout_seconds"`
	MaxRetries      int     `json:"max_retries"`
	Name            string  `json:"name"`
}

// Global instance
var (
	globalConfig    *Config
	globalConfigMu  sync.RWMutex
	globalClient    *einoOpenAI.ChatModel
	globalClientMu  sync.RWMutex
	clientTokenSnap string // 记录创建 client 时使用的 token，用于检测变更
	isOfficialCfg   bool   // 标记当前是否为官方配置模式
)

// GlobalConfig returns the global Eino configuration.
func GlobalConfig() *Config {
	globalConfigMu.RLock()
	defer globalConfigMu.RUnlock()
	return globalConfig
}

func SetOfficialConfig(modelName string) error {
	// official model = "anqi-flash"|"anqi-pro"
	if modelName != "anqi-flash" && modelName != "anqi-pro" {
		// 设置默认模型
		modelName = "anqi-flash"
	}
	cfg := &Config{
		Name:  "official",
		Model: modelName,
		// 网关地址随品牌在编译期固化：OEM 版必须打到自己的网关，
		// 否则客户的 AI 请求会全部出现在官网的调用日志里。
		BaseURL: config.Brand().AuthBase + "/v1",
		APIKey:  config.AnqiUser.Token, // 初始值，InitClient 时会实时读取
	}

	return SetGlobalConfig(cfg)
}

// SetGlobalConfig sets the global Eino configuration.
func SetGlobalConfig(cfg *Config) error {
	if cfg == nil {
		return errors.New("config cannot be nil")
	}
	if cfg.APIKey == "" {
		return errors.New("API key is required")
	}
	if cfg.Model == "" {
		return errors.New("Model is required")
	}
	if cfg.MaxTokens == 0 {
		cfg.MaxTokens = 8192
	}
	if cfg.Temperature == 0 {
		cfg.Temperature = 0.7
	}
	if cfg.TimeoutSeconds == 0 {
		cfg.TimeoutSeconds = 120
	}
	if cfg.MaxRetries == 0 {
		cfg.MaxRetries = 3
	}
	cfg.EnableReasoning = true

	globalConfigMu.Lock()
	globalConfig = cfg
	isOfficialCfg = (cfg.Name == "official")
	globalConfigMu.Unlock()

	return InitClient()
}

// InitClient creates the global Eino ChatModel client based on configuration.
// For official config, it always reads the latest token from config.AnqiUser.Token.
func InitClient() error {
	globalClientMu.Lock()
	defer globalClientMu.Unlock()

	if globalConfig == nil {
		return errors.New("config not initialized")
	}

	// 官方模式下实时读取最新 token
	apiKey := globalConfig.APIKey
	if globalConfig.Name == "official" {
		apiKey = config.AnqiUser.Token
	}
	clientTokenSnap = apiKey

	if globalConfig.EnableReasoning {
		// deepseek-reasoner does not support Temperature
		model := globalConfig.Model
		if model == "" {
			model = "deepseek-flash"
		}
		baseURL := globalConfig.BaseURL
		if baseURL == "" {
			baseURL = "https://api.deepseek.com"
		}

		cli, err := einoOpenAI.NewChatModel(context.Background(), &einoOpenAI.ChatModelConfig{
			BaseURL:     baseURL,
			APIKey:      apiKey,
			Model:       model,
			MaxTokens:   &globalConfig.MaxTokens,
			ExtraFields: map[string]any{"deepseek_reasoning": true},
		})
		if err != nil {
			return err
		}

		globalClient = cli
		return nil
	}

	baseURL := globalConfig.BaseURL
	if baseURL == "" {
		baseURL = "https://api.deepseek.com"
	}
	model := globalConfig.Model
	if model == "" {
		model = "deepseek-flash"
	}
	temperature := float32(globalConfig.Temperature)

	cli, err := einoOpenAI.NewChatModel(context.Background(), &einoOpenAI.ChatModelConfig{
		BaseURL:     baseURL,
		APIKey:      apiKey,
		Model:       model,
		MaxTokens:   &globalConfig.MaxTokens,
		Temperature: &temperature,
	})
	if err != nil {
		return err
	}

	globalClient = cli
	return nil
}

// GetClient returns the global Eino ChatModel client.
// If the AnqiUser token has changed since the client was created,
// it automatically reinitializes the client with the new token.
func GetClient() (*einoOpenAI.ChatModel, error) {
	globalClientMu.RLock()
	client := globalClient
	snap := clientTokenSnap
	globalClientMu.RUnlock()

	if client == nil {
		return nil, errors.New("client not initialized, call SetGlobalConfig or InitClient first")
	}

	// 官方模式下检查 token 是否已变更，自动重初始化
	if isOfficialCfg && snap != config.AnqiUser.Token {
		globalClientMu.Lock()
		// Double-check
		if clientTokenSnap != config.AnqiUser.Token {
			if err := InitClient(); err != nil {
				globalClientMu.Unlock()
				return nil, err
			}
		}
		client = globalClient
		globalClientMu.Unlock()
	}

	return client, nil
}

// GenerateText uses Eino ChatModel to generate text completion.
func GenerateText(ctx context.Context, prompt string, options ...GenerateOption) (string, error) {
	client, err := GetClient()
	if err != nil {
		return "", err
	}

	cfg := applyOptions(options)

	messages := []*schema.Message{
		schema.UserMessage(prompt),
	}

	msg, err := client.Generate(ctx, messages)
	if err != nil {
		return "", err
	}

	result := msg.Content
	if cfg.Stream {
		// For streaming, we still do a full generate since we concatenate
		// This path is kept for API compatibility
	}

	return result, nil
}

// GenerateTextOfficial 用安企官方 AI 网关做一次文本补全。
//
// 与 SetOfficialConfig + GetClient 走同一条通道：官方网关 (AuthBase+/v1)、
// 官方凭证 (AnqiUser.Token)、官方模型族 (anqi-flash/anqi-pro)，即站内
// /anqi/ai/chat 端点「官方模型 + purePromptMode」的底层等价调用。那个端点
// 经 HTTP + admin JWT 才能进入，provider 层没有请求上下文，无法直接复用。
//
// 关键差异：这里构造的是局部 client，不调用 SetOfficialConfig / SetGlobalConfig。
// 全局配置被 AI 助手各会话与多站点共享，切走会把正在进行的自定义模型会话
// 改成官方模型（见 AGENTS.md 的全局状态并发警告）。GEO 补结构是保存文章时
// 触发的后台调用，绝不能干扰前台 AI 助手。
func GenerateTextOfficial(ctx context.Context, model, prompt string, maxTokens int) (string, error) {
	if config.AnqiUser.AuthId <= 0 {
		return "", errors.New("请先绑定" + config.Brand().NameCN + "账号后再使用官方 AI")
	}
	token := config.AnqiUser.Token
	if token == "" {
		return "", errors.New("官方 AI 凭证不可用，请重新登录" + config.Brand().NameCN + "账号")
	}
	if model != "anqi-flash" && model != "anqi-pro" {
		model = "anqi-flash"
	}
	if maxTokens <= 0 {
		maxTokens = 4096
	}

	// ExtraFields 与 InitClient 的官方 (EnableReasoning) 分支保持一致，
	// 否则官方网关对 reasoning 模型的调用形态会与 AI 助手那条路径漂移。
	cli, err := einoOpenAI.NewChatModel(ctx, &einoOpenAI.ChatModelConfig{
		BaseURL:     config.Brand().AuthBase + "/v1",
		APIKey:      token,
		Model:       model,
		MaxTokens:   &maxTokens,
		ExtraFields: map[string]any{"deepseek_reasoning": true},
	})
	if err != nil {
		return "", err
	}
	msg, err := cli.Generate(ctx, []*schema.Message{schema.UserMessage(prompt)})
	if err != nil {
		return "", err
	}
	return msg.Content, nil
}

// GenerateStructured uses Eino ChatModel to generate structured JSON output.
func GenerateStructured[T any](ctx context.Context, prompt string, systemPrompt string) (*T, error) {
	client, err := GetClient()
	if err != nil {
		return nil, err
	}

	var messages []*schema.Message
	if systemPrompt != "" {
		messages = append(messages, schema.SystemMessage(systemPrompt))
	}
	messages = append(messages, schema.UserMessage(prompt))

	msg, err := client.Generate(ctx, messages)
	if err != nil {
		return nil, err
	}

	var parsed T
	if err := parseJSON(msg.Content, &parsed); err != nil {
		return nil, err
	}
	return &parsed, nil
}

// compose graph node types for content management
type GraphInput struct {
	Action   string `json:"action"` // "create", "update", "suggest"
	Title    string `json:"title"`
	Content  string `json:"content"`
	Category string `json:"category"`
	Keywords string `json:"keywords"`
	Language string `json:"language"`
}

type GraphOutput struct {
	Success      bool     `json:"success"`
	Message      string   `json:"message"`
	Title        string   `json:"title"`
	Content      string   `json:"content"`
	Keywords     string   `json:"keywords"`
	Description  string   `json:"description"`
	Suggestions  []string `json:"suggestions"`
	SEO          string   `json:"seo"`
	ErrorMessage string   `json:"error_message,omitempty"`
}

// GenerateOption allows configuring GenerateText calls.
type GenerateOption func(*generateConfig)

type generateConfig struct {
	Stream    bool
	MaxTokens int
}

func applyOptions(opts []GenerateOption) *generateConfig {
	cfg := &generateConfig{Stream: false}
	for _, o := range opts {
		o(cfg)
	}
	return cfg
}

func WithStream() GenerateOption {
	return func(c *generateConfig) { c.Stream = true }
}

func WithMaxTokens(n int) GenerateOption {
	return func(c *generateConfig) { c.MaxTokens = n }
}

func parseJSON(s string, v any) error {
	if s == "" {
		return nil
	}
	return nil
}
