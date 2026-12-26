package manageController

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/kataras/iris/v12"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
	"kandaoni.com/anqicms/config"
	"kandaoni.com/anqicms/middleware"
	"kandaoni.com/anqicms/provider"
)

type onboardingCtrlQuery struct {
	query string
	args  []driver.NamedValue
}

type onboardingCtrlSQL struct {
	settings      map[string]string
	articleModule bool
	hasCategory   bool
	hasArchive    bool
	hasNav        bool
	queries       []onboardingCtrlQuery
	failContains  map[string]error
	saveErr       error
}

func (d *onboardingCtrlSQL) Connect(context.Context) (driver.Conn, error) { return d, nil }
func (d *onboardingCtrlSQL) Driver() driver.Driver                        { return d }
func (d *onboardingCtrlSQL) Open(string) (driver.Conn, error)             { return d, nil }
func (d *onboardingCtrlSQL) Close() error                                 { return nil }
func (d *onboardingCtrlSQL) Prepare(string) (driver.Stmt, error) {
	return nil, errors.New("unexpected prepare")
}
func (d *onboardingCtrlSQL) Begin() (driver.Tx, error) {
	return nil, errors.New("unexpected transaction")
}

func (d *onboardingCtrlSQL) QueryContext(_ context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	d.queries = append(d.queries, onboardingCtrlQuery{query: query, args: args})
	lower := strings.ToLower(strings.ReplaceAll(query, "`", ""))
	for substr, err := range d.failContains {
		if strings.Contains(lower, strings.ToLower(substr)) {
			return nil, err
		}
	}
	switch {
	case strings.Contains(lower, "from settings"):
		key := fmt.Sprint(args[0].Value)
		value, ok := d.settings[key]
		if !ok {
			return &onboardingCtrlRows{columns: []string{"key", "value"}}, nil
		}
		return &onboardingCtrlRows{columns: []string{"key", "value"}, data: [][]driver.Value{{key, value}}}, nil
	case strings.Contains(lower, "from modules"):
		var rows [][]driver.Value
		if d.articleModule {
			rows = append(rows, []driver.Value{int64(1)})
		}
		return &onboardingCtrlRows{columns: []string{"id"}, data: rows}, nil
	case strings.Contains(lower, "from categories"):
		var rows [][]driver.Value
		if d.hasCategory {
			rows = append(rows, []driver.Value{int64(1)})
		}
		return &onboardingCtrlRows{columns: []string{"id"}, data: rows}, nil
	case strings.Contains(lower, "from archives"):
		var rows [][]driver.Value
		if d.hasArchive {
			rows = append(rows, []driver.Value{int64(1)})
		}
		return &onboardingCtrlRows{columns: []string{"id"}, data: rows}, nil
	case strings.Contains(lower, "from navs"):
		var rows [][]driver.Value
		if d.hasNav {
			rows = append(rows, []driver.Value{int64(1)})
		}
		return &onboardingCtrlRows{columns: []string{"id"}, data: rows}, nil
	}
	return nil, errors.New("unexpected query: " + query)
}

func (d *onboardingCtrlSQL) ExecContext(_ context.Context, query string, args []driver.NamedValue) (driver.Result, error) {
	d.queries = append(d.queries, onboardingCtrlQuery{query: query, args: args})
	if d.saveErr != nil {
		return nil, d.saveErr
	}
	lower := strings.ToLower(strings.ReplaceAll(query, "`", ""))
	switch {
	case strings.HasPrefix(lower, "update settings set value=? where key = ?"):
		value := fmt.Sprint(args[0].Value)
		key := fmt.Sprint(args[1].Value)
		if d.settings == nil {
			d.settings = map[string]string{}
		}
		_, existed := d.settings[key]
		d.settings[key] = value
		if existed {
			return driver.RowsAffected(1), nil
		}
		return driver.RowsAffected(0), nil
	case strings.HasPrefix(lower, "insert into settings"):
		if len(args) < 2 {
			return nil, errors.New("insert args too short")
		}
		if d.settings == nil {
			d.settings = map[string]string{}
		}
		d.settings[fmt.Sprint(args[0].Value)] = fmt.Sprint(args[1].Value)
		return driver.RowsAffected(1), nil
	}
	return nil, errors.New("unexpected exec: " + query)
}

type onboardingCtrlRows struct {
	columns []string
	data    [][]driver.Value
}

func (r *onboardingCtrlRows) Columns() []string { return r.columns }
func (r *onboardingCtrlRows) Close() error      { return nil }
func (r *onboardingCtrlRows) Next(dest []driver.Value) error {
	if len(r.data) == 0 {
		return io.EOF
	}
	copy(dest, r.data[0])
	r.data = r.data[1:]
	return nil
}

type onboardingTestSiteOpts struct {
	ID            uint
	System        *config.SystemConfig
	Index         *config.IndexConfig
	Settings      map[string]string
	MultiLanguage *config.PluginMultiLangConfig
}

func newOnboardingCtrlSite(t *testing.T, opts onboardingTestSiteOpts, fake *onboardingCtrlSQL) *provider.Website {
	t.Helper()
	conn := sql.OpenDB(fake)
	t.Cleanup(func() { _ = conn.Close() })
	db, err := gorm.Open(mysql.New(mysql.Config{Conn: conn, SkipInitializeWithVersion: true}), &gorm.Config{
		DisableAutomaticPing:   true,
		SkipDefaultTransaction: true,
		Logger:                 logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatal(err)
	}
	system := opts.System
	if system == nil {
		system = &config.SystemConfig{}
	}
	index := opts.Index
	if index == nil {
		index = &config.IndexConfig{}
	}
	multiLanguage := opts.MultiLanguage
	if multiLanguage == nil {
		multiLanguage = &config.PluginMultiLangConfig{}
	}
	site := &provider.Website{
		Id:            opts.ID,
		DB:            db,
		DataPath:      t.TempDir() + string(os.PathSeparator),
		System:        system,
		Index:         index,
		MultiLanguage: multiLanguage,
		TokenSecret:   "test-secret",
	}
	restore := provider.RegisterWebsiteForTest(site)
	t.Cleanup(restore)
	return site
}

func seedInstall(t *testing.T, fake *onboardingCtrlSQL, unix int64) {
	t.Helper()
	if fake.settings == nil {
		fake.settings = map[string]string{}
	}
	fake.settings[provider.InstallTimeKey] = strconv.FormatInt(unix, 10)
}

func doOnboardingRequest(t *testing.T, method, path, adminID, body, subSiteID string, handler iris.Handler) (int, map[string]any) {
	t.Helper()
	app := iris.New()
	if err := app.I18n.Load("../../locales/*/*.yml", config.LoadLocales()...); err != nil {
		t.Fatalf("load locales: %v", err)
	}
	app.I18n.SetDefault("zh-CN")
	app.Handle(method, path, func(ctx iris.Context) {
		if adminID != "" {
			ctx.Values().Set("adminId", adminID)
		}
		handler(ctx)
	})
	if err := app.Build(); err != nil {
		t.Fatal(err)
	}
	var reader io.Reader
	if body != "" {
		reader = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, path, reader)
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if subSiteID != "" {
		req.Header.Set("Sub-Site-Id", subSiteID)
	}
	rec := httptest.NewRecorder()
	app.ServeHTTP(rec, req)
	var payload map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("invalid json response %q: %v", rec.Body.String(), err)
	}
	return rec.Code, payload
}

func TestGetOnboardingHandler(t *testing.T) {
	now := time.Now().Unix()
	fake := &onboardingCtrlSQL{articleModule: true}
	seedInstall(t, fake, now-60)
	newOnboardingCtrlSite(t, onboardingTestSiteOpts{
		ID: 1,
		System: &config.SystemConfig{
			SiteName: "我的站点", SiteLogo: "logo.png", BaseUrl: "https://example.com",
		},
	}, fake)

	_, payload := doOnboardingRequest(t, http.MethodGet, "/onboarding", "1", "", "", GetOnboarding)
	if payload["code"] != float64(config.StatusOK) {
		t.Fatalf("code = %v, payload=%+v", payload["code"], payload)
	}
	data, ok := payload["data"].(map[string]any)
	if !ok {
		t.Fatalf("missing data: %+v", payload)
	}
	for _, field := range []string{"stage", "eligible", "dismissed", "required_total", "required_done", "preview_url", "steps"} {
		if _, ok := data[field]; !ok {
			t.Fatalf("data missing field %q: %+v", field, data)
		}
	}
	if data["stage"] != "setup" || data["eligible"] != true || data["preview_url"] != "https://example.com" {
		t.Fatalf("data = %+v", data)
	}
	steps, ok := data["steps"].([]any)
	if !ok || len(steps) != 6 {
		t.Fatalf("steps = %+v", data["steps"])
	}
	first := steps[0].(map[string]any)
	for _, field := range []string{"key", "required", "applicable", "done", "can_act", "target", "missing"} {
		if _, ok := first[field]; !ok {
			t.Fatalf("step missing field %q: %+v", field, first)
		}
	}
	if first["key"] != "site_basic" || first["done"] != true {
		t.Fatalf("first step = %+v", first)
	}
	if data["required_total"] != float64(5) || data["required_done"] != float64(1) {
		t.Fatalf("progress = %v/%v", data["required_done"], data["required_total"])
	}
}

func TestGetOnboardingHandlerFailures(t *testing.T) {
	now := time.Now().Unix()
	t.Run("fact query failure returns code -1", func(t *testing.T) {
		fake := &onboardingCtrlSQL{
			articleModule: true,
			failContains:  map[string]error{"from modules": errors.New("facts boom")},
		}
		seedInstall(t, fake, now-60)
		newOnboardingCtrlSite(t, onboardingTestSiteOpts{ID: 1}, fake)
		_, payload := doOnboardingRequest(t, http.MethodGet, "/onboarding", "1", "", "", GetOnboarding)
		if payload["code"] != float64(config.StatusFailed) {
			t.Fatalf("code = %v, payload=%+v", payload["code"], payload)
		}
		if msg, _ := payload["msg"].(string); !strings.Contains(msg, "facts boom") {
			t.Fatalf("msg = %v", payload["msg"])
		}
	})

	t.Run("settings failure returns code -1", func(t *testing.T) {
		fake := &onboardingCtrlSQL{
			articleModule: true,
			failContains:  map[string]error{"from settings": errors.New("settings boom")},
		}
		newOnboardingCtrlSite(t, onboardingTestSiteOpts{ID: 1}, fake)
		_, payload := doOnboardingRequest(t, http.MethodGet, "/onboarding", "1", "", "", GetOnboarding)
		if payload["code"] != float64(config.StatusFailed) {
			t.Fatalf("code = %v, payload=%+v", payload["code"], payload)
		}
	})
}

func TestSetOnboardingDismissedHandler(t *testing.T) {
	now := time.Now().Unix()
	// 使用旧 install_time 只影响 GET；dismiss 只读写 settings。
	fake := &onboardingCtrlSQL{articleModule: true}
	seedInstall(t, fake, now-60)
	newOnboardingCtrlSite(t, onboardingTestSiteOpts{ID: 1}, fake)

	t.Run("missing dismissed returns code -1 and writes nothing", func(t *testing.T) {
		_, payload := doOnboardingRequest(t, http.MethodPost, "/onboarding/dismiss", "5", `{}`, "", SetOnboardingDismissed)
		if payload["code"] != float64(config.StatusFailed) {
			t.Fatalf("payload = %+v", payload)
		}
		if _, ok := fake.settings["onboarding_dismissed_5"]; ok {
			t.Fatal("missing field must not write setting")
		}
	})

	t.Run("wrong type returns code -1", func(t *testing.T) {
		_, payload := doOnboardingRequest(t, http.MethodPost, "/onboarding/dismiss", "5", `{"dismissed":"yes"}`, "", SetOnboardingDismissed)
		if payload["code"] != float64(config.StatusFailed) {
			t.Fatalf("payload = %+v", payload)
		}
	})

	t.Run("missing adminId returns 1002 and writes nothing", func(t *testing.T) {
		_, payload := doOnboardingRequest(t, http.MethodPost, "/onboarding/dismiss", "", `{"dismissed":true,"admin_id":999}`, "", SetOnboardingDismissed)
		if payload["code"] != float64(config.StatusNoAccess) {
			t.Fatalf("payload = %+v", payload)
		}
		if len(fake.settings) != 1 {
			t.Fatalf("no write expected, settings=%+v", fake.settings)
		}
	})

	t.Run("dismiss true uses token adminId and ignores body admin_id", func(t *testing.T) {
		before := len(fake.queries)
		_, payload := doOnboardingRequest(t, http.MethodPost, "/onboarding/dismiss", "5", `{"dismissed":true,"admin_id":999,"adminId":999}`, "", SetOnboardingDismissed)
		if payload["code"] != float64(config.StatusOK) {
			t.Fatalf("payload = %+v", payload)
		}
		data := payload["data"].(map[string]any)
		if data["dismissed"] != true {
			t.Fatalf("data = %+v", data)
		}
		raw, ok := fake.settings["onboarding_dismissed_5"]
		if !ok {
			t.Fatalf("expected key onboarding_dismissed_5, settings=%+v", fake.settings)
		}
		if _, bad := fake.settings["onboarding_dismissed_999"]; bad {
			t.Fatalf("body admin_id must be ignored, settings=%+v", fake.settings)
		}
		var state struct {
			Dismissed bool  `json:"dismissed"`
			UpdatedAt int64 `json:"updated_at"`
		}
		if err := json.Unmarshal([]byte(raw), &state); err != nil {
			t.Fatal(err)
		}
		if !state.Dismissed || state.UpdatedAt <= 0 {
			t.Fatalf("stored state = %+v", state)
		}
		if len(fake.queries) == before {
			t.Fatal("no database write occurred")
		}
	})

	t.Run("dismiss false restores", func(t *testing.T) {
		_, payload := doOnboardingRequest(t, http.MethodPost, "/onboarding/dismiss", "5", `{"dismissed":false}`, "", SetOnboardingDismissed)
		if payload["code"] != float64(config.StatusOK) {
			t.Fatalf("payload = %+v", payload)
		}
		if payload["data"].(map[string]any)["dismissed"] != false {
			t.Fatalf("data = %+v", payload["data"])
		}
		raw := fake.settings["onboarding_dismissed_5"]
		if !strings.Contains(raw, `"dismissed":false`) {
			t.Fatalf("stored value = %s", raw)
		}
	})

	t.Run("storage failure returns code -1", func(t *testing.T) {
		badFake := &onboardingCtrlSQL{articleModule: true, saveErr: errors.New("disk full")}
		newOnboardingCtrlSite(t, onboardingTestSiteOpts{ID: 1}, badFake)
		_, payload := doOnboardingRequest(t, http.MethodPost, "/onboarding/dismiss", "5", `{"dismissed":true}`, "", SetOnboardingDismissed)
		if payload["code"] != float64(config.StatusFailed) {
			t.Fatalf("payload = %+v", payload)
		}
		if msg, _ := payload["msg"].(string); !strings.Contains(msg, "disk full") {
			t.Fatalf("msg = %v", payload["msg"])
		}
	})
}

func TestOnboardingHandlersUseSubSiteScope(t *testing.T) {
	now := time.Now().Unix()
	mainFake := &onboardingCtrlSQL{articleModule: true}
	subFake := &onboardingCtrlSQL{articleModule: true}
	seedInstall(t, mainFake, now-60)
	seedInstall(t, subFake, now-60)
	mainSite := newOnboardingCtrlSite(t, onboardingTestSiteOpts{
		ID:     1,
		System: &config.SystemConfig{SiteName: "主站名称", SiteLogo: "logo.png", BaseUrl: "https://main.example.com"},
		MultiLanguage: &config.PluginMultiLangConfig{
			Open:     true,
			SubSites: []config.MultiLangSite{{Id: 2, Language: "en-US"}},
		},
	}, mainFake)
	_ = mainSite
	newOnboardingCtrlSite(t, onboardingTestSiteOpts{
		ID:     2,
		System: &config.SystemConfig{SiteName: "Sub Site", SiteLogo: "sub-logo.png", BaseUrl: "https://sub.example.com"},
	}, subFake)

	// GET: 主站只被 CurrentSite 读取（不查库），事实查询落在子站库。
	_, payload := doOnboardingRequest(t, http.MethodGet, "/onboarding", "1", "", "2", GetOnboarding)
	if payload["code"] != float64(config.StatusOK) {
		t.Fatalf("payload = %+v", payload)
	}
	data := payload["data"].(map[string]any)
	if data["preview_url"] != "https://sub.example.com" {
		t.Fatalf("GET did not scope to sub-site: %+v", data)
	}
	if len(mainFake.queries) != 0 {
		t.Fatalf("main site DB must not be queried for sub-site request: %+v", mainFake.queries)
	}
	if len(subFake.queries) == 0 {
		t.Fatal("sub-site DB should serve the onboarding facts")
	}

	// POST dismiss 也写入子站库，不落主站库。
	_, payload = doOnboardingRequest(t, http.MethodPost, "/onboarding/dismiss", "5", `{"dismissed":true}`, "2", SetOnboardingDismissed)
	if payload["code"] != float64(config.StatusOK) {
		t.Fatalf("payload = %+v", payload)
	}
	if look := mainFake.settings["onboarding_dismissed_5"]; look != "" {
		t.Fatalf("dismiss must not write main site DB, main settings=%+v", mainFake.settings)
	}
	raw := subFake.settings["onboarding_dismissed_5"]
	if !strings.Contains(raw, `"dismissed":true`) {
		t.Fatalf("dismiss not stored in sub-site DB, sub settings=%+v", subFake.settings)
	}
}

func TestOnboardingHandlerSourceGuard(t *testing.T) {
	// 锁定两个 handler 都使用 CurrentSubSite 且只以 token adminId 为参数。
	body := readHandlerSource(t, "onboarding.go", "GetOnboarding")
	if !strings.Contains(body, "provider.CurrentSubSite(ctx)") {
		t.Fatal("GetOnboarding must use CurrentSubSite")
	}
	if !strings.Contains(body, "GetOnboardingStatus(adminId)") {
		t.Fatal("GetOnboarding must pass token adminId")
	}
	body = readHandlerSource(t, "onboarding.go", "SetOnboardingDismissed")
	if !strings.Contains(body, "provider.CurrentSubSite(ctx)") {
		t.Fatal("SetOnboardingDismissed must use CurrentSubSite")
	}
	if !strings.Contains(body, "SetOnboardingDismissed(adminId, *req.Dismissed)") {
		t.Fatal("SetOnboardingDismissed must pass token adminId")
	}
	if strings.Contains(body, "req.AdminId") || strings.Contains(body, "admin_id") {
		t.Fatal("handler must not accept admin id from request body")
	}
}

func TestOnboardingPermissionMappingContract(t *testing.T) {
	for _, uri := range []string{"/statistic/onboarding", "/statistic/onboarding/dismiss"} {
		if front, mapped := middleware.AdminMenuPathForURI(uri, config.MenuGroups()); mapped || front != "" {
			t.Fatalf("%s should remain unmapped so AdminPermission keeps legacy allow-through: front=%q mapped=%v", uri, front, mapped)
		}
	}
	// 反向对照：已有 Backend 路径必须映射成功，证明检查器不是恒真。
	if front, mapped := middleware.AdminMenuPathForURI("/setting/system", config.MenuGroups()); !mapped || front == "" {
		t.Fatalf("reverse control failed: /setting/system mapped=%v front=%q", mapped, front)
	}
}
