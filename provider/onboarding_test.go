package provider

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
	"kandaoni.com/anqicms/config"
	"kandaoni.com/anqicms/model"
	"kandaoni.com/anqicms/response"
)

type fakeOnboardingQuery struct {
	query string
	args  []driver.NamedValue
}

// fakeOnboardingSQL 模拟 onboarding 用到的查询面，记录每条 SQL 供形状断言与短路断言。
type fakeOnboardingSQL struct {
	settings        map[string]string
	admins          map[uint]uint // admin id -> group id
	adminGroupPerms map[uint][]string
	articleModules  []uint
	categories      []fakeOnboardingCategory
	archives        []uint // module ids
	navs            []uint
	queries         []fakeOnboardingQuery
	failContains    map[string]error
	saveErr         error
}

type fakeOnboardingCategory struct {
	moduleID uint
	typ      uint
}

func (d *fakeOnboardingSQL) Connect(context.Context) (driver.Conn, error) { return d, nil }
func (d *fakeOnboardingSQL) Driver() driver.Driver                        { return d }
func (d *fakeOnboardingSQL) Open(string) (driver.Conn, error)             { return d, nil }
func (d *fakeOnboardingSQL) Close() error                                 { return nil }
func (d *fakeOnboardingSQL) Prepare(string) (driver.Stmt, error) {
	return nil, errors.New("unexpected prepare")
}
func (d *fakeOnboardingSQL) Begin() (driver.Tx, error) {
	return nil, errors.New("unexpected transaction")
}

func (d *fakeOnboardingSQL) QueryContext(_ context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	d.queries = append(d.queries, fakeOnboardingQuery{query: query, args: args})
	norm := strings.ReplaceAll(query, "`", "")
	lower := strings.ToLower(norm)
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
			return &fakeOnboardingRows{columns: []string{"key", "value"}}, nil
		}
		return &fakeOnboardingRows{
			columns: []string{"key", "value"},
			data:    [][]driver.Value{{key, value}},
		}, nil
	case strings.Contains(lower, "from admins"):
		id := uint(asFakeInt(args[0].Value))
		groupID, ok := d.admins[id]
		if !ok {
			return &fakeOnboardingRows{columns: []string{"id", "group_id"}}, nil
		}
		return &fakeOnboardingRows{
			columns: []string{"id", "group_id"},
			data:    [][]driver.Value{{int64(id), int64(groupID)}},
		}, nil
	case strings.Contains(lower, "from admin_groups"):
		id := uint(asFakeInt(args[0].Value))
		perms, ok := d.adminGroupPerms[id]
		if !ok {
			return &fakeOnboardingRows{columns: []string{"id", "setting"}}, nil
		}
		buf, _ := json.Marshal(model.GroupSetting{Permissions: perms})
		return &fakeOnboardingRows{
			columns: []string{"id", "setting"},
			data:    [][]driver.Value{{int64(id), string(buf)}},
		}, nil
	case strings.Contains(lower, "from modules"):
		rows := make([][]driver.Value, 0, len(d.articleModules))
		for _, id := range d.articleModules {
			rows = append(rows, []driver.Value{int64(id)})
		}
		return &fakeOnboardingRows{columns: []string{"id"}, data: rows}, nil
	case strings.Contains(lower, "from categories"):
		if len(args) < 2 {
			return nil, errors.New("categories query missing args")
		}
		// GORM 生成 module_id IN (?) AND type <> ? LIMIT ?，末尾 ? 是 LIMIT。
		moduleArgs := args
		if strings.Contains(lower, "limit ?") && len(moduleArgs) > 0 {
			moduleArgs = moduleArgs[:len(moduleArgs)-1]
		}
		if len(moduleArgs) < 2 {
			return nil, errors.New("categories query args too short")
		}
		moduleIDs := make([]uint, 0, len(moduleArgs)-1)
		for _, arg := range moduleArgs[:len(moduleArgs)-1] {
			moduleIDs = append(moduleIDs, uint(asFakeInt(arg.Value)))
		}
		pageType := uint(asFakeInt(moduleArgs[len(moduleArgs)-1].Value))
		var rows [][]driver.Value
		for i, c := range d.categories {
			if fakeContainsUint(moduleIDs, c.moduleID) && c.typ != pageType {
				rows = append(rows, []driver.Value{int64(i + 1)})
				break
			}
		}
		return &fakeOnboardingRows{columns: []string{"id"}, data: rows}, nil
	case strings.Contains(lower, "from archives"):
		moduleArgs := args
		if strings.Contains(lower, "limit ?") && len(moduleArgs) > 0 {
			moduleArgs = moduleArgs[:len(moduleArgs)-1]
		}
		moduleIDs := make([]uint, 0, len(moduleArgs))
		for _, arg := range moduleArgs {
			moduleIDs = append(moduleIDs, uint(asFakeInt(arg.Value)))
		}
		var rows [][]driver.Value
		for i, moduleID := range d.archives {
			if fakeContainsUint(moduleIDs, moduleID) {
				rows = append(rows, []driver.Value{int64(i + 1)})
				break
			}
		}
		return &fakeOnboardingRows{columns: []string{"id"}, data: rows}, nil
	case strings.Contains(lower, "from navs"):
		if len(d.navs) == 0 {
			return &fakeOnboardingRows{columns: []string{"id"}}, nil
		}
		return &fakeOnboardingRows{
			columns: []string{"id"},
			data:    [][]driver.Value{{int64(d.navs[0])}},
		}, nil
	}
	return nil, errors.New("unexpected query: " + query)
}

func (d *fakeOnboardingSQL) ExecContext(_ context.Context, query string, args []driver.NamedValue) (driver.Result, error) {
	d.queries = append(d.queries, fakeOnboardingQuery{query: query, args: args})
	if d.saveErr != nil {
		return nil, d.saveErr
	}
	norm := strings.ToLower(strings.ReplaceAll(query, "`", ""))
	switch {
	case strings.HasPrefix(norm, "update settings set value=? where key = ?"):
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
	case strings.HasPrefix(norm, "insert into settings"):
		if len(args) < 2 {
			return nil, errors.New("insert settings args too short")
		}
		key := fmt.Sprint(args[0].Value)
		value := fmt.Sprint(args[1].Value)
		if d.settings == nil {
			d.settings = map[string]string{}
		}
		d.settings[key] = value
		return driver.RowsAffected(1), nil
	}
	return nil, errors.New("unexpected exec: " + query)
}

type fakeOnboardingRows struct {
	columns []string
	data    [][]driver.Value
}

func (r *fakeOnboardingRows) Columns() []string { return r.columns }
func (r *fakeOnboardingRows) Close() error      { return nil }
func (r *fakeOnboardingRows) Next(dest []driver.Value) error {
	if len(r.data) == 0 {
		return io.EOF
	}
	copy(dest, r.data[0])
	r.data = r.data[1:]
	return nil
}

func asFakeInt(v driver.Value) int64 {
	switch x := v.(type) {
	case int64:
		return x
	case uint64:
		return int64(x)
	case int:
		return int64(x)
	case uint:
		return int64(x)
	case int32:
		return int64(x)
	case uint32:
		return int64(x)
	case string:
		n, _ := strconv.ParseInt(x, 10, 64)
		return n
	}
	return 0
}

func fakeContainsUint(list []uint, v uint) bool {
	for _, item := range list {
		if item == v {
			return true
		}
	}
	return false
}

func newOnboardingTestWebsite(t *testing.T, fake *fakeOnboardingSQL) *Website {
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
	return &Website{
		Id:       1,
		DB:       db,
		DataPath: t.TempDir() + string(filepath.Separator),
		System:   &config.SystemConfig{},
		Index:    &config.IndexConfig{},
	}
}

func seedOnboardingInstallTime(t *testing.T, fake *fakeOnboardingSQL, unix int64) {
	t.Helper()
	if fake.settings == nil {
		fake.settings = map[string]string{}
	}
	fake.settings[InstallTimeKey] = strconv.FormatInt(unix, 10)
}

func fixOnboardingNow(t *testing.T, unix int64) {
	t.Helper()
	prev := onboardingNow
	onboardingNow = func() time.Time { return time.Unix(unix, 0) }
	t.Cleanup(func() { onboardingNow = prev })
}

func stepByKey(t *testing.T, steps []response.OnboardingStep, key string) response.OnboardingStep {
	t.Helper()
	for _, step := range steps {
		if step.Key == key {
			return step
		}
	}
	t.Fatalf("step %q not found in %+v", key, steps)
	return response.OnboardingStep{}
}

func TestEvaluateOnboarding(t *testing.T) {
	super := func() *onboardingFacts {
		return &onboardingFacts{
			System:           &config.SystemConfig{},
			Index:            &config.IndexConfig{},
			HasArticleModule: true,
			SuperAdmin:       true,
		}
	}

	t.Run("empty new content site is 0 of 5", func(t *testing.T) {
		status := evaluateOnboarding(super(), false)
		if status.Stage != "setup" || !status.Eligible || status.Dismissed {
			t.Fatalf("unexpected stage: %+v", status)
		}
		if status.RequiredTotal != 5 || status.RequiredDone != 0 {
			t.Fatalf("progress = %d/%d, want 0/5", status.RequiredDone, status.RequiredTotal)
		}
		if len(status.Steps) != 6 {
			t.Fatalf("steps = %d, want 6", len(status.Steps))
		}
		wantOrder := []string{
			OnboardingStepSiteBasic, OnboardingStepHomepageTDK, OnboardingStepFirstCategory,
			OnboardingStepFirstArchive, OnboardingStepNavigation, OnboardingStepBackup,
		}
		for i, key := range wantOrder {
			if status.Steps[i].Key != key {
				t.Fatalf("step[%d] = %q, want %q", i, status.Steps[i].Key, key)
			}
		}
		site := stepByKey(t, status.Steps, OnboardingStepSiteBasic)
		if site.Done || len(site.Missing) != 2 || site.Missing[0] != "site_name" || site.Missing[1] != "site_logo" {
			t.Fatalf("site_basic = %+v", site)
		}
		tdk := stepByKey(t, status.Steps, OnboardingStepHomepageTDK)
		if tdk.Done || len(tdk.Missing) != 2 || tdk.Missing[0] != "seo_title" || tdk.Missing[1] != "seo_description" {
			t.Fatalf("homepage_tdk = %+v", tdk)
		}
		for _, key := range []string{OnboardingStepFirstCategory, OnboardingStepFirstArchive, OnboardingStepNavigation} {
			step := stepByKey(t, status.Steps, key)
			if step.Done || !step.Required || !step.Applicable || step.Missing == nil || len(step.Missing) != 0 {
				t.Fatalf("%s = %+v", key, step)
			}
		}
		backup := stepByKey(t, status.Steps, OnboardingStepBackup)
		if backup.Required || backup.Done || backup.Applicable != true {
			t.Fatalf("backup = %+v", backup)
		}
	})

	t.Run("site name placeholder and logo progression", func(t *testing.T) {
		brandName := config.Brand().Name
		facts := super()
		facts.System = &config.SystemConfig{SiteName: brandName}
		step := stepByKey(t, evaluateOnboarding(facts, false).Steps, OnboardingStepSiteBasic)
		if step.Done || len(step.Missing) != 2 {
			t.Fatalf("brand placeholder should still miss name and logo: %+v", step)
		}
		facts.System = &config.SystemConfig{SiteName: "  " + config.Brand().NameCN + " "}
		step = stepByKey(t, evaluateOnboarding(facts, false).Steps, OnboardingStepSiteBasic)
		if step.Done || len(step.Missing) != 2 {
			t.Fatalf("brand CN placeholder should still miss name and logo: %+v", step)
		}
		facts.System = &config.SystemConfig{SiteName: "我的站点"}
		step = stepByKey(t, evaluateOnboarding(facts, false).Steps, OnboardingStepSiteBasic)
		if step.Done || len(step.Missing) != 1 || step.Missing[0] != "site_logo" {
			t.Fatalf("missing only logo: %+v", step)
		}
		facts.System.SiteLogo = " /upload/logo.png "
		step = stepByKey(t, evaluateOnboarding(facts, false).Steps, OnboardingStepSiteBasic)
		if !step.Done || len(step.Missing) != 0 {
			t.Fatalf("site_basic should be done: %+v", step)
		}
	})

	t.Run("homepage TDK requires title and description", func(t *testing.T) {
		for _, tc := range []struct {
			title, desc string
			wantDone    bool
			wantMissing []string
		}{
			{"标题", "", false, []string{"seo_description"}},
			{"", "描述", false, []string{"seo_title"}},
			{"  ", "描述", false, []string{"seo_title"}},
			{"标题", "描述", true, []string{}},
		} {
			facts := super()
			facts.Index = &config.IndexConfig{SeoTitle: tc.title, SeoDescription: tc.desc}
			step := stepByKey(t, evaluateOnboarding(facts, false).Steps, OnboardingStepHomepageTDK)
			if step.Done != tc.wantDone || len(step.Missing) != len(tc.wantMissing) {
				t.Fatalf("title=%q desc=%q -> %+v", tc.title, tc.desc, step)
			}
			for i := range tc.wantMissing {
				if step.Missing[i] != tc.wantMissing[i] {
					t.Fatalf("title=%q desc=%q missing=%v, want %v", tc.title, tc.desc, step.Missing, tc.wantMissing)
				}
			}
		}
	})

	t.Run("no article module excludes two steps from denominator", func(t *testing.T) {
		facts := super()
		facts.HasArticleModule = false
		facts.HasCategory = true
		facts.HasArchive = true
		facts.System = &config.SystemConfig{SiteName: "站点", SiteLogo: "logo.png"}
		facts.Index = &config.IndexConfig{SeoTitle: "标题", SeoDescription: "描述"}
		facts.HasNav = true
		status := evaluateOnboarding(facts, false)
		if status.RequiredTotal != 3 || status.RequiredDone != 3 || status.Eligible || status.Stage != "operating" {
			t.Fatalf("status = %+v", status)
		}
		for _, key := range []string{OnboardingStepFirstCategory, OnboardingStepFirstArchive} {
			step := stepByKey(t, status.Steps, key)
			if step.Applicable || step.Required || step.Done {
				t.Fatalf("%s should be non-applicable: %+v", key, step)
			}
		}
	})

	t.Run("backup optional and does not affect required denominator", func(t *testing.T) {
		facts := super()
		facts.HasBackup = true
		status := evaluateOnboarding(facts, false)
		if status.RequiredDone != 0 || status.RequiredTotal != 5 {
			t.Fatalf("backup counted in required progress: %+v", status)
		}
		backup := stepByKey(t, status.Steps, OnboardingStepBackup)
		if !backup.Done || backup.Required {
			t.Fatalf("backup = %+v", backup)
		}
		if status.Stage != "setup" {
			t.Fatalf("optional backup alone must not complete onboarding: %+v", status)
		}
	})

	t.Run("dismissed switches stage to operating while eligible remains", func(t *testing.T) {
		status := evaluateOnboarding(super(), true)
		if !status.Eligible || status.Stage != "operating" || !status.Dismissed {
			t.Fatalf("status = %+v", status)
		}
		if len(status.Steps) != 6 {
			t.Fatalf("dismissed should still return steps: %+v", status.Steps)
		}
	})

	t.Run("all required done becomes operating and keeps steps", func(t *testing.T) {
		facts := super()
		facts.System = &config.SystemConfig{SiteName: "站点", SiteLogo: "logo.png", BaseUrl: " https://example.com "}
		facts.Index = &config.IndexConfig{SeoTitle: "标题", SeoDescription: "描述"}
		facts.HasCategory = true
		facts.HasArchive = true
		facts.HasNav = true
		facts.HasBackup = true
		status := evaluateOnboarding(facts, false)
		if status.Eligible || status.Stage != "operating" || status.RequiredDone != 5 || status.RequiredTotal != 5 {
			t.Fatalf("status = %+v", status)
		}
		if len(status.Steps) != 6 || status.Steps[0].Key != OnboardingStepSiteBasic {
			t.Fatalf("complete status should still return ordered steps: %+v", status.Steps)
		}
		if status.PreviewURL != "https://example.com" {
			t.Fatalf("preview_url = %q", status.PreviewURL)
		}
	})

	t.Run("can_act follows prefix permission semantics", func(t *testing.T) {
		facts := super()
		facts.SuperAdmin = false
		facts.Permissions = []string{"/setting/tdk", "/setting/nav", "/archive", "/plugin/system"}
		status := evaluateOnboarding(facts, false)
		if stepByKey(t, status.Steps, OnboardingStepSiteBasic).CanAct {
			t.Fatal("site_basic should not be actionable without /setting/system permission")
		}
		for _, key := range []string{OnboardingStepHomepageTDK, OnboardingStepFirstCategory, OnboardingStepFirstArchive, OnboardingStepNavigation, OnboardingStepBackup} {
			if !stepByKey(t, status.Steps, key).CanAct {
				t.Fatalf("%s should be actionable under prefix permissions", key)
			}
		}
		if status.RequiredTotal != 5 {
			t.Fatalf("permission must not change denominator: %+v", status)
		}
	})

	t.Run("parent permission covers child target like backend", func(t *testing.T) {
		facts := super()
		facts.SuperAdmin = false
		facts.Permissions = []string{"/setting"}
		status := evaluateOnboarding(facts, false)
		if !stepByKey(t, status.Steps, OnboardingStepSiteBasic).CanAct || !stepByKey(t, status.Steps, OnboardingStepHomepageTDK).CanAct {
			t.Fatal("permission /setting must cover /setting/* targets")
		}
		if stepByKey(t, status.Steps, OnboardingStepFirstCategory).CanAct {
			t.Fatal("permission /setting must not cover /archive/* targets")
		}
	})
}

func TestOnboardingShortCircuitAndWindow(t *testing.T) {
	const nowUnix int64 = 1798248000 // 2026-12-26 fixed

	t.Run("shop mode does not query database", func(t *testing.T) {
		fixOnboardingNow(t, nowUnix)
		fake := &fakeOnboardingSQL{}
		w := newOnboardingTestWebsite(t, fake)
		w.System.ShopMode = 1
		seedOnboardingInstallTime(t, fake, nowUnix-3600)
		status, err := w.GetOnboardingStatus(1)
		if err != nil {
			t.Fatal(err)
		}
		if status.Stage != "operating" || status.Eligible || len(status.Steps) != 0 || status.Steps == nil || status.RequiredTotal != 0 {
			t.Fatalf("status = %+v", status)
		}
		if len(fake.queries) != 0 {
			t.Fatalf("shop mode must short-circuit before DB access: %+v", fake.queries)
		}
	})

	t.Run("install time missing does not query facts", func(t *testing.T) {
		fixOnboardingNow(t, nowUnix)
		fake := &fakeOnboardingSQL{}
		w := newOnboardingTestWebsite(t, fake)
		status, err := w.GetOnboardingStatus(1)
		if err != nil {
			t.Fatal(err)
		}
		if status.Stage != "operating" || len(status.Steps) != 0 || status.Steps == nil || status.Eligible {
			t.Fatalf("status = %+v", status)
		}
		if len(fake.queries) != 1 || !strings.Contains(strings.ToLower(fake.queries[0].query), "settings") {
			t.Fatalf("only install_time read expected, got %+v", fake.queries)
		}
	})

	t.Run("invalid install time is treated as operating", func(t *testing.T) {
		fixOnboardingNow(t, nowUnix)
		fake := &fakeOnboardingSQL{settings: map[string]string{InstallTimeKey: "not-a-number"}}
		w := newOnboardingTestWebsite(t, fake)
		status, err := w.GetOnboardingStatus(1)
		if err != nil {
			t.Fatal(err)
		}
		if status.Stage != "operating" || len(status.Steps) != 0 {
			t.Fatalf("status = %+v", status)
		}
		if len(fake.queries) != 1 {
			t.Fatalf("facts must not be queried: %+v", fake.queries)
		}
	})

	t.Run("older than 30 days skips facts and backup scan", func(t *testing.T) {
		fixOnboardingNow(t, nowUnix)
		fake := &fakeOnboardingSQL{}
		w := newOnboardingTestWebsite(t, fake)
		seedOnboardingInstallTime(t, fake, nowUnix-onboardingWindowSeconds-1)
		// Even with local backup files on disk, the short-circuit must not surface steps.
		if err := os.MkdirAll(filepath.Join(w.DataPath, "backup"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(w.DataPath, "backup", "old.sql"), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
		status, err := w.GetOnboardingStatus(1)
		if err != nil {
			t.Fatal(err)
		}
		if status.Stage != "operating" || status.Eligible || len(status.Steps) != 0 || status.Steps == nil {
			t.Fatalf("status = %+v", status)
		}
		if len(fake.queries) != 1 {
			t.Fatalf("expired window must skip facts: %+v", fake.queries)
		}
	})

	t.Run("within window reads facts and builds complete status", func(t *testing.T) {
		fixOnboardingNow(t, nowUnix)
		fake := &fakeOnboardingSQL{
			articleModules: []uint{1},
			categories:     []fakeOnboardingCategory{{moduleID: 1, typ: config.CategoryTypeArchive}},
			navs:           []uint{1},
		}
		w := newOnboardingTestWebsite(t, fake)
		seedOnboardingInstallTime(t, fake, nowUnix-3600)
		w.System.SiteName = "我的站点"
		w.System.SiteLogo = "logo.png"
		w.System.BaseUrl = " https://example.com "
		w.Index.SeoTitle = "首页标题"
		status, err := w.GetOnboardingStatus(1)
		if err != nil {
			t.Fatal(err)
		}
		if status.Stage != "setup" || !status.Eligible || status.RequiredDone != 3 || status.RequiredTotal != 5 {
			t.Fatalf("status = %+v", status)
		}
		if status.PreviewURL != "https://example.com" {
			t.Fatalf("preview_url = %q", status.PreviewURL)
		}
		if len(status.Steps) != 6 {
			t.Fatalf("steps = %d", len(status.Steps))
		}
		// 3 required done: site_basic, first_category, navigation; TDK missing desc, archive missing.
		tdk := stepByKey(t, status.Steps, OnboardingStepHomepageTDK)
		if tdk.Done || len(tdk.Missing) != 1 || tdk.Missing[0] != "seo_description" {
			t.Fatalf("tdk = %+v", tdk)
		}
		if stepByKey(t, status.Steps, OnboardingStepFirstArchive).Done {
			t.Fatal("archive step should require archives table row")
		}
	})

	t.Run("all required done returns operating with steps and backup fact", func(t *testing.T) {
		fixOnboardingNow(t, nowUnix)
		fake := &fakeOnboardingSQL{
			articleModules: []uint{1},
			categories:     []fakeOnboardingCategory{{moduleID: 1, typ: config.CategoryTypeArchive}},
			archives:       []uint{1},
			navs:           []uint{1},
		}
		w := newOnboardingTestWebsite(t, fake)
		seedOnboardingInstallTime(t, fake, nowUnix-3600)
		w.System.SiteName = "我的站点"
		w.System.SiteLogo = "logo.png"
		w.Index.SeoTitle = "首页标题"
		w.Index.SeoDescription = "首页描述"
		backupDir := filepath.Join(w.DataPath, "backup")
		if err := os.MkdirAll(backupDir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(backupDir, "20261226.zip"), []byte("zip"), 0o644); err != nil {
			t.Fatal(err)
		}
		status, err := w.GetOnboardingStatus(1)
		if err != nil {
			t.Fatal(err)
		}
		if status.Stage != "operating" || status.Eligible || status.RequiredDone != 5 || status.RequiredTotal != 5 {
			t.Fatalf("status = %+v", status)
		}
		if len(status.Steps) != 6 {
			t.Fatalf("steps = %d", len(status.Steps))
		}
		if !stepByKey(t, status.Steps, OnboardingStepBackup).Done {
			t.Fatal("local zip backup should satisfy optional backup step")
		}
	})

	t.Run("facts use only article module rows", func(t *testing.T) {
		fixOnboardingNow(t, nowUnix)
		fake := &fakeOnboardingSQL{
			articleModules: []uint{1},
			categories:     []fakeOnboardingCategory{{moduleID: 2, typ: config.CategoryTypeArchive}},
			archives:       []uint{2},
		}
		w := newOnboardingTestWebsite(t, fake)
		seedOnboardingInstallTime(t, fake, nowUnix-3600)
		status, err := w.GetOnboardingStatus(1)
		if err != nil {
			t.Fatal(err)
		}
		if stepByKey(t, status.Steps, OnboardingStepFirstCategory).Done {
			t.Fatal("category under product module must not satisfy first_category")
		}
		if stepByKey(t, status.Steps, OnboardingStepFirstArchive).Done {
			t.Fatal("archive under product module must not satisfy first_archive")
		}
	})

	t.Run("product-only site marks article steps non-applicable", func(t *testing.T) {
		fixOnboardingNow(t, nowUnix)
		fake := &fakeOnboardingSQL{}
		w := newOnboardingTestWebsite(t, fake)
		seedOnboardingInstallTime(t, fake, nowUnix-3600)
		status, err := w.GetOnboardingStatus(1)
		if err != nil {
			t.Fatal(err)
		}
		if status.RequiredTotal != 3 {
			t.Fatalf("required_total = %d, want 3", status.RequiredTotal)
		}
		for _, key := range []string{OnboardingStepFirstCategory, OnboardingStepFirstArchive} {
			step := stepByKey(t, status.Steps, key)
			if step.Applicable || step.Required || step.Done {
				t.Fatalf("%s = %+v", key, step)
			}
		}
	})

	t.Run("category page type does not satisfy first_category", func(t *testing.T) {
		fixOnboardingNow(t, nowUnix)
		fake := &fakeOnboardingSQL{
			articleModules: []uint{1},
			categories:     []fakeOnboardingCategory{{moduleID: 1, typ: config.CategoryTypePage}},
		}
		w := newOnboardingTestWebsite(t, fake)
		seedOnboardingInstallTime(t, fake, nowUnix-3600)
		status, err := w.GetOnboardingStatus(1)
		if err != nil {
			t.Fatal(err)
		}
		if stepByKey(t, status.Steps, OnboardingStepFirstCategory).Done {
			t.Fatal("page category must not satisfy first_category")
		}
	})

	t.Run("dismissed state suppresses setup", func(t *testing.T) {
		fixOnboardingNow(t, nowUnix)
		fake := &fakeOnboardingSQL{}
		w := newOnboardingTestWebsite(t, fake)
		seedOnboardingInstallTime(t, fake, nowUnix-3600)
		if err := w.SetOnboardingDismissed(7, true); err != nil {
			t.Fatal(err)
		}
		status, err := w.GetOnboardingStatus(7)
		if err != nil {
			t.Fatal(err)
		}
		if status.Stage != "operating" || !status.Dismissed || !status.Eligible || len(status.Steps) != 6 {
			t.Fatalf("status = %+v", status)
		}
	})
}

func TestOnboardingPermissions(t *testing.T) {
	const nowUnix int64 = 1798248000

	newSite := func(t *testing.T, fake *fakeOnboardingSQL) *Website {
		t.Helper()
		fixOnboardingNow(t, nowUnix)
		seedOnboardingInstallTime(t, fake, nowUnix-3600)
		return newOnboardingTestWebsite(t, fake)
	}

	t.Run("super admin id 1 can act on every step", func(t *testing.T) {
		fake := &fakeOnboardingSQL{}
		w := newSite(t, fake)
		status, err := w.GetOnboardingStatus(1)
		if err != nil {
			t.Fatal(err)
		}
		for _, step := range status.Steps {
			if !step.CanAct {
				t.Fatalf("step %s not actionable for super admin", step.Key)
			}
		}
	})

	t.Run("admin in group 1 is super admin", func(t *testing.T) {
		fake := &fakeOnboardingSQL{admins: map[uint]uint{2: 1}}
		w := newSite(t, fake)
		status, err := w.GetOnboardingStatus(2)
		if err != nil {
			t.Fatal(err)
		}
		for _, step := range status.Steps {
			if !step.CanAct {
				t.Fatalf("step %s not actionable for group 1 admin", step.Key)
			}
		}
	})

	t.Run("restricted admin only loses uncovered steps", func(t *testing.T) {
		fake := &fakeOnboardingSQL{
			admins:          map[uint]uint{3: 2},
			adminGroupPerms: map[uint][]string{2: {"/setting/tdk", "/archive"}},
			articleModules:  []uint{1},
		}
		w := newSite(t, fake)
		status, err := w.GetOnboardingStatus(3)
		if err != nil {
			t.Fatal(err)
		}
		if stepByKey(t, status.Steps, OnboardingStepSiteBasic).CanAct {
			t.Fatal("site_basic should be denied without /setting/system")
		}
		if !stepByKey(t, status.Steps, OnboardingStepHomepageTDK).CanAct {
			t.Fatal("homepage_tdk should be allowed by /setting/tdk")
		}
		if stepByKey(t, status.Steps, OnboardingStepNavigation).CanAct {
			t.Fatal("navigation should be denied without /setting/nav")
		}
		if stepByKey(t, status.Steps, OnboardingStepBackup).CanAct {
			t.Fatal("backup should be denied without /plugin/system/backup")
		}
		if !stepByKey(t, status.Steps, OnboardingStepFirstCategory).CanAct || !stepByKey(t, status.Steps, OnboardingStepFirstArchive).CanAct {
			t.Fatal("/archive should cover archive steps")
		}
		if status.RequiredTotal != 5 {
			t.Fatalf("permissions must not shrink denominator: %+v", status)
		}
	})

	t.Run("legacy permission aliases are normalized in collected facts", func(t *testing.T) {
		fake := &fakeOnboardingSQL{
			admins:          map[uint]uint{4: 3},
			adminGroupPerms: map[uint][]string{3: {"/plugin/withdraw"}},
		}
		w := newSite(t, fake)
		facts, err := w.collectOnboardingFacts(4)
		if err != nil {
			t.Fatal(err)
		}
		if len(facts.Permissions) != 1 || facts.Permissions[0] != "/plugin/commerce/finance" {
			t.Fatalf("permissions not normalized: %+v", facts.Permissions)
		}
	})

	t.Run("missing admin or missing group yields no permissions", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			fake *fakeOnboardingSQL
			id   uint
		}{
			{"admin missing", &fakeOnboardingSQL{}, 99},
			{"group missing", &fakeOnboardingSQL{admins: map[uint]uint{5: 88}}, 5},
		} {
			t.Run(tc.name, func(t *testing.T) {
				w := newSite(t, tc.fake)
				status, err := w.GetOnboardingStatus(tc.id)
				if err != nil {
					t.Fatal(err)
				}
				for _, step := range status.Steps {
					if step.CanAct {
						t.Fatalf("step %s must not be actionable", step.Key)
					}
				}
			})
		}
	})

	t.Run("database errors in admin lookup propagate", func(t *testing.T) {
		cases := []struct {
			name string
			fake *fakeOnboardingSQL
			id   uint
		}{
			{
				name: "admins query error",
				fake: &fakeOnboardingSQL{
					failContains: map[string]error{"from admins": errors.New("admins db down")},
				},
				id: 3,
			},
			{
				name: "admin_groups query error",
				fake: &fakeOnboardingSQL{
					admins:       map[uint]uint{3: 2},
					failContains: map[string]error{"from admin_groups": errors.New("groups db down")},
				},
				id: 3,
			},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				w := newSite(t, tc.fake)
				status, err := w.GetOnboardingStatus(tc.id)
				if err == nil {
					t.Fatalf("expected error, got status=%+v", status)
				}
				if status != nil {
					t.Fatalf("status must be nil on error, got %+v", status)
				}
			})
		}
	})
}

func TestOnboardingDismissedPersistence(t *testing.T) {
	const nowUnix int64 = 1798248000
	t.Run("write read roundtrip and per-admin isolation", func(t *testing.T) {
		fixOnboardingNow(t, nowUnix)
		fake := &fakeOnboardingSQL{}
		w := newOnboardingTestWebsite(t, fake)
		if err := w.SetOnboardingDismissed(5, true); err != nil {
			t.Fatal(err)
		}
		raw, ok := fake.settings[onboardingDismissedKey(5)]
		if !ok {
			t.Fatalf("expected setting key %s, settings=%+v", onboardingDismissedKey(5), fake.settings)
		}
		var state onboardingDismissedState
		if err := json.Unmarshal([]byte(raw), &state); err != nil {
			t.Fatal(err)
		}
		if !state.Dismissed || state.UpdatedAt != nowUnix {
			t.Fatalf("state = %+v", state)
		}
		if got, err := w.readOnboardingDismissed(5); err != nil || !got {
			t.Fatalf("read dismissed admin 5 = %v, %v", got, err)
		}
		if got, err := w.readOnboardingDismissed(6); err != nil || got {
			t.Fatalf("admin 6 must not see admin 5 dismissal: %v, %v", got, err)
		}
		if err := w.SetOnboardingDismissed(5, false); err != nil {
			t.Fatal(err)
		}
		if got, err := w.readOnboardingDismissed(5); err != nil || got {
			t.Fatalf("restore dismissed=false failed: %v, %v", got, err)
		}
	})

	t.Run("dismiss requires database", func(t *testing.T) {
		w := &Website{}
		if err := w.SetOnboardingDismissed(1, true); err == nil {
			t.Fatal("SetOnboardingDismissed with nil DB must return error")
		}
		if _, err := w.GetOnboardingStatus(1); err == nil {
			t.Fatal("GetOnboardingStatus with nil DB must return error")
		}
	})

	t.Run("invalid stored JSON counts as not dismissed", func(t *testing.T) {
		fake := &fakeOnboardingSQL{}
		w := newOnboardingTestWebsite(t, fake)
		fake.settings = map[string]string{onboardingDismissedKey(8): "{bad"}
		if got, err := w.readOnboardingDismissed(8); err != nil || got {
			t.Fatalf("invalid JSON should be treated as not dismissed without error: %v, %v", got, err)
		}
	})

	t.Run("db read error propagates", func(t *testing.T) {
		fixOnboardingNow(t, nowUnix)
		fake := &fakeOnboardingSQL{
			failContains: map[string]error{"from settings": errors.New("boom-settings")},
		}
		w := newOnboardingTestWebsite(t, fake)
		seedOnboardingInstallTime(t, fake, nowUnix-3600)
		if _, err := w.GetOnboardingStatus(1); err == nil || !strings.Contains(err.Error(), "boom-settings") {
			t.Fatalf("expected settings error, got %v", err)
		}
	})

	t.Run("db write error propagates", func(t *testing.T) {
		fake := &fakeOnboardingSQL{saveErr: errors.New("boom-write")}
		w := newOnboardingTestWebsite(t, fake)
		if err := w.SetOnboardingDismissed(1, true); err == nil || !strings.Contains(err.Error(), "boom-write") {
			t.Fatalf("expected write error, got %v", err)
		}
	})
}

func TestOnboardingFactSQLErrorsAndShape(t *testing.T) {
	const nowUnix int64 = 1798248000

	t.Run("fact query errors propagate instead of degrading to incomplete", func(t *testing.T) {
		for _, substr := range []string{"from modules", "from categories", "from archives", "from navs"} {
			t.Run(substr, func(t *testing.T) {
				fixOnboardingNow(t, nowUnix)
				fake := &fakeOnboardingSQL{
					articleModules: []uint{1},
					navs:           []uint{1},
					failContains:   map[string]error{substr: errors.New("boom-" + substr)},
				}
				w := newOnboardingTestWebsite(t, fake)
				seedOnboardingInstallTime(t, fake, nowUnix-3600)
				_, err := w.GetOnboardingStatus(1)
				if err == nil || !strings.Contains(err.Error(), "boom-"+substr) {
					t.Fatalf("expected error containing boom-%s, got %v", substr, err)
				}
			})
		}
	})

	t.Run("sql shape and no remote backup listing", func(t *testing.T) {
		fixOnboardingNow(t, nowUnix)
		fake := &fakeOnboardingSQL{
			articleModules: []uint{3},
			navs:           []uint{1},
		}
		w := newOnboardingTestWebsite(t, fake)
		seedOnboardingInstallTime(t, fake, nowUnix-3600)
		if _, err := w.GetOnboardingStatus(1); err != nil {
			t.Fatal(err)
		}
		var modulesQ, categoriesQ, archivesQ, navsQ string
		for _, q := range fake.queries {
			norm := strings.ToLower(strings.ReplaceAll(q.query, "`", ""))
			switch {
			case strings.Contains(norm, "from modules"):
				modulesQ = norm
			case strings.Contains(norm, "from categories"):
				categoriesQ = norm
			case strings.Contains(norm, "from archives"):
				archivesQ = norm
			case strings.Contains(norm, "from navs"):
				navsQ = norm
			case strings.Contains(norm, "from archive_drafts") || strings.Contains(norm, "backup_oss") || strings.Contains(norm, "storage"):
				t.Fatalf("unexpected query during onboarding: %s", q.query)
			}
		}
		if modulesQ == "" || categoriesQ == "" || archivesQ == "" || navsQ == "" {
			t.Fatalf("missing fact queries: modules=%q categories=%q archives=%q navs=%q", modulesQ, categoriesQ, archivesQ, navsQ)
		}
		if !strings.Contains(modulesQ, "status") || !strings.Contains(modulesQ, "kind") {
			t.Fatalf("modules query must filter enabled article modules: %s", modulesQ)
		}
		for _, item := range []struct {
			name, sql string
		}{
			{"categories", categoriesQ},
			{"archives", archivesQ},
			{"navs", navsQ},
		} {
			if !strings.Contains(item.sql, "limit") {
				t.Fatalf("%s query missing LIMIT: %s", item.name, item.sql)
			}
			var limitArg int64
			for _, q := range fake.queries {
				if strings.Contains(strings.ToLower(strings.ReplaceAll(q.query, "`", "")), "from "+item.name) && len(q.args) > 0 {
					limitArg = asFakeInt(q.args[len(q.args)-1].Value)
					if item.name == "categories" || item.name == "archives" {
						// 末尾参数是 LIMIT 1（页面分类参数在其前方）
						if item.name == "categories" && len(q.args) >= 2 {
							limitArg = asFakeInt(q.args[len(q.args)-1].Value)
						}
					}
					break
				}
			}
			if limitArg != 1 {
				t.Fatalf("%s query LIMIT arg = %d, want 1", item.name, limitArg)
			}
		}
		if !strings.Contains(categoriesQ, "module_id") || !strings.Contains(categoriesQ, "type") {
			t.Fatalf("categories query shape invalid: %s", categoriesQ)
		}
		if !strings.Contains(archivesQ, "module_id") || strings.Contains(archivesQ, "archive_drafts") {
			t.Fatalf("archives query shape invalid: %s", archivesQ)
		}
		if strings.Contains(navsQ, "status") || strings.Contains(navsQ, "where") {
			t.Fatalf("navs query must not filter status: %s", navsQ)
		}
		// 分类查询最后一个参数是页面分类类型（Page=3），模块条件是文章模型 id。
		var categoryQuery *fakeOnboardingQuery
		for i := range fake.queries {
			if strings.Contains(strings.ToLower(strings.ReplaceAll(fake.queries[i].query, "`", "")), "from categories") {
				categoryQuery = &fake.queries[i]
				break
			}
		}
		if categoryQuery == nil || len(categoryQuery.args) != 3 {
			t.Fatalf("unexpected categories args: %+v", categoryQuery)
		}
		if asFakeInt(categoryQuery.args[0].Value) != 3 ||
			asFakeInt(categoryQuery.args[1].Value) != int64(config.CategoryTypePage) ||
			asFakeInt(categoryQuery.args[2].Value) != 1 {
			t.Fatalf("categories args = %+v", categoryQuery.args)
		}
	})

	t.Run("source never calls remote backup listing in onboarding", func(t *testing.T) {
		src, err := os.ReadFile("onboarding.go")
		if err != nil {
			t.Fatal(err)
		}
		body := string(src)
		for _, forbidden := range []string{"GetBackupList(", "listBackupOssObjects(", "GetStorage("} {
			if strings.Contains(body, forbidden) {
				t.Fatalf("provider/onboarding.go must not call %s", forbidden)
			}
		}
		// 反向对照：检查器确实能识别被禁止的调用。
		if !onboardingSourceHasForbiddenCall("func x() { w.GetBackupList() }") {
			t.Fatal("forbidden-call checker is inert")
		}
	})
}

var onboardingForbiddenCallPattern = regexp.MustCompile(`GetBackupList\(|listBackupOssObjects\(|GetStorage\(`)

func onboardingSourceHasForbiddenCall(src string) bool {
	return onboardingForbiddenCallPattern.MatchString(src)
}

func TestOnboardingBackupFact(t *testing.T) {
	for _, tc := range []struct {
		name  string
		fname string
		want  bool
	}{
		{"sql", "backup.sql", true},
		{"zip", "backup.zip", true},
		{"remote sidecar", "backup.sql.remark.json", true},
		{"unrelated", "readme.txt", false},
		{"nested dir", "nested.zip", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := &Website{DataPath: t.TempDir() + string(filepath.Separator)}
			backupDir := filepath.Join(w.DataPath, "backup")
			if err := os.MkdirAll(backupDir, 0o755); err != nil {
				t.Fatal(err)
			}
			target := filepath.Join(backupDir, tc.fname)
			if tc.name == "nested dir" {
				if err := os.MkdirAll(target, 0o755); err != nil {
					t.Fatal(err)
				}
			} else if err := os.WriteFile(target, []byte("x"), 0o644); err != nil {
				t.Fatal(err)
			}
			if got := w.hasLocalBackup(); got != tc.want {
				t.Fatalf("hasLocalBackup() = %v, want %v", got, tc.want)
			}
		})
	}

	t.Run("backup scan failure does not block status", func(t *testing.T) {
		const nowUnix int64 = 1798248000
		fixOnboardingNow(t, nowUnix)
		fake := &fakeOnboardingSQL{articleModules: []uint{1}, navs: []uint{1}}
		w := newOnboardingTestWebsite(t, fake)
		seedOnboardingInstallTime(t, fake, nowUnix-3600)
		// DataPath points to a regular file, so scanning DataPath/backup fails with ENOTDIR.
		badFile := filepath.Join(t.TempDir(), "not-a-dir")
		if err := os.WriteFile(badFile, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
		w.DataPath = badFile + string(filepath.Separator)
		status, err := w.GetOnboardingStatus(1)
		if err != nil {
			t.Fatalf("backup scan failure must not fail onboarding: %v", err)
		}
		if stepByKey(t, status.Steps, OnboardingStepBackup).Done {
			t.Fatal("backup should be incomplete when scan fails")
		}
	})

	t.Run("scheduled backup enabled satisfies optional step without scan", func(t *testing.T) {
		const nowUnix int64 = 1798248000
		fixOnboardingNow(t, nowUnix)
		fake := &fakeOnboardingSQL{articleModules: []uint{1}, navs: []uint{1}}
		w := newOnboardingTestWebsite(t, fake)
		seedOnboardingInstallTime(t, fake, nowUnix-3600)
		w.PluginBackupSchedule = &config.PluginBackupScheduleConfig{Enabled: true}
		status, err := w.GetOnboardingStatus(1)
		if err != nil {
			t.Fatal(err)
		}
		if !stepByKey(t, status.Steps, OnboardingStepBackup).Done {
			t.Fatal("enabled schedule should satisfy backup step")
		}
	})
}
