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
	"strconv"
	"strings"
	"testing"

	"github.com/kataras/iris/v12"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
	"kandaoni.com/anqicms/config"
	"kandaoni.com/anqicms/provider"
)

// attachmentAltSQL 是 AttachmentEdit 链路的最小假库：保存一条附件记录，
// 捕获 UPDATE attachments 的 SET 参数，供断言落库值。
type attachmentAltSQL struct {
	fileName     string
	fileLocation string
	updates      map[string]driver.Value
	updateCount  int
}

func (d *attachmentAltSQL) Connect(context.Context) (driver.Conn, error) { return d, nil }
func (d *attachmentAltSQL) Driver() driver.Driver                        { return d }
func (d *attachmentAltSQL) Open(string) (driver.Conn, error)             { return d, nil }
func (d *attachmentAltSQL) Close() error                                 { return nil }
func (d *attachmentAltSQL) Prepare(string) (driver.Stmt, error) {
	return nil, errors.New("unexpected prepare")
}
func (d *attachmentAltSQL) Begin() (driver.Tx, error) {
	return nil, errors.New("unexpected transaction")
}

func (d *attachmentAltSQL) QueryContext(_ context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	lower := strings.ToLower(strings.ReplaceAll(query, "`", ""))
	switch {
	case strings.Contains(lower, "from attachments"):
		id := int64(0)
		if len(args) > 0 {
			switch v := args[0].Value.(type) {
			case int64:
				id = v
			case uint64:
				id = int64(v)
			}
		}
		return &attachmentAltRows{
			columns: []string{"id", "file_name", "file_location", "is_image", "logo", "is_remote"},
			data: [][]driver.Value{{
				id, d.fileName, d.fileLocation, int64(1), "", int64(0),
			}},
		}, nil
	case strings.Contains(lower, "from admins"):
		return &attachmentAltRows{columns: []string{"id"}}, nil
	}
	return nil, errors.New("unexpected query: " + query)
}

func (d *attachmentAltSQL) ExecContext(_ context.Context, query string, args []driver.NamedValue) (driver.Result, error) {
	lower := strings.ToLower(strings.ReplaceAll(query, "`", ""))
	switch {
	case strings.HasPrefix(lower, "update attachments"):
		if d.updates == nil {
			d.updates = map[string]driver.Value{}
		}
		// SET 子句里的 `col`=? 顺序即 args 顺序
		setClause := lower
		if idx := strings.Index(setClause, " set "); idx >= 0 {
			setClause = setClause[idx+len(" set "):]
		}
		if idx := strings.Index(setClause, " where "); idx >= 0 {
			setClause = setClause[:idx]
		}
		argIdx := 0
		for _, part := range strings.Split(setClause, ",") {
			part = strings.TrimSpace(part)
			eq := strings.Index(part, "=")
			if eq < 0 {
				continue
			}
			col := strings.Trim(strings.TrimSpace(part[:eq]), "`")
			if argIdx < len(args) {
				d.updates[col] = args[argIdx].Value
			}
			argIdx++
		}
		d.updateCount++
		if v, ok := d.updates["file_name"]; ok {
			if s, ok := v.(string); ok {
				d.fileName = s
			}
		}
		if v, ok := d.updates["file_location"]; ok {
			if s, ok := v.(string); ok {
				d.fileLocation = s
			}
		}
		return driver.RowsAffected(1), nil
	case strings.HasPrefix(lower, "insert into admin_logs"):
		return driver.RowsAffected(1), nil
	}
	return nil, errors.New("unexpected exec: " + query)
}

type attachmentAltRows struct {
	columns []string
	data    [][]driver.Value
}

func (r *attachmentAltRows) Columns() []string { return r.columns }
func (r *attachmentAltRows) Close() error      { return nil }
func (r *attachmentAltRows) Next(dest []driver.Value) error {
	if len(r.data) == 0 {
		return io.EOF
	}
	copy(dest, r.data[0])
	r.data = r.data[1:]
	return nil
}

func newAttachmentEditSite(t *testing.T, fake *attachmentAltSQL) {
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
	site := &provider.Website{
		Id:            1,
		DB:            db,
		DataPath:      t.TempDir() + "/",
		System:        &config.SystemConfig{},
		Index:         &config.IndexConfig{},
		MultiLanguage: &config.PluginMultiLangConfig{},
		PluginStorage: &config.PluginStorageConfig{StorageUrl: "https://cdn.example.com"},
		TokenSecret:   "test-secret",
	}
	restore := provider.RegisterWebsiteForTest(site)
	t.Cleanup(restore)
}

func postAttachmentEdit(t *testing.T, body string) map[string]any {
	t.Helper()
	app := iris.New()
	if err := app.I18n.Load("../../locales/*/*.yml", config.LoadLocales()...); err != nil {
		t.Fatalf("load locales: %v", err)
	}
	app.I18n.SetDefault("zh-CN")
	app.Handle(http.MethodPost, "/attachment/edit", func(ctx iris.Context) {
		ctx.Values().Set("adminId", "1")
		AttachmentEdit(ctx)
	})
	if err := app.Build(); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "/attachment/edit", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	app.ServeHTTP(rec, req)
	var payload map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("invalid json response %q: %v", rec.Body.String(), err)
	}
	return payload
}

// 编辑入口通过 alt 改名后：响应里 file_name 与 alt 必须同为归一化后的新值，
// 且落库值一致；空白归一化规则与上传路径（provider.NormalizeAttachmentAlt）统一。
func TestAttachmentEditAltNormalizesAndSyncsResponse(t *testing.T) {
	fake := &attachmentAltSQL{fileName: "旧 ALT", fileLocation: "uploads/2027/01/1.jpg"}
	newAttachmentEditSite(t, fake)

	payload := postAttachmentEdit(t, `{"id":7,"alt":"  产品\n主图\t 示例 "}`)
	if payload["code"] != float64(config.StatusOK) {
		t.Fatalf("code = %v, payload=%+v", payload["code"], payload)
	}
	data, ok := payload["data"].(map[string]any)
	if !ok {
		t.Fatalf("missing data: %+v", payload)
	}
	const want = "产品 主图 示例"
	if data["file_name"] != want || data["alt"] != want {
		t.Fatalf("file_name=%v alt=%v，期望均为 %q", data["file_name"], data["alt"], want)
	}
	if got := fake.updates["file_name"]; got != want {
		t.Fatalf("落库 file_name=%v，期望 %q", got, want)
	}
	if fake.updateCount != 1 {
		t.Fatalf("应写库一次，实际 %d", fake.updateCount)
	}

	// 反向对照：纯空白 alt 不触发改名，保留原值。
	fake2 := &attachmentAltSQL{fileName: "保留名称", fileLocation: "uploads/2027/01/2.jpg"}
	newAttachmentEditSite(t, fake2)
	payload2 := postAttachmentEdit(t, `{"id":8,"alt":"  \n\t "}`)
	data2, ok := payload2["data"].(map[string]any)
	if !ok {
		t.Fatalf("missing data: %+v", payload2)
	}
	if data2["file_name"] != "保留名称" || data2["alt"] != "保留名称" {
		t.Fatalf("纯空白 alt 不应改写: file_name=%v alt=%v", data2["file_name"], data2["alt"])
	}
	if fake2.updateCount != 0 {
		t.Fatalf("纯空白 alt 不应写库，实际 %d", fake2.updateCount)
	}
}

// 经 file_name 改名同样要同步响应里的 alt（与 GetThumb 约定一致）。
func TestAttachmentEditFileNameSyncsAlt(t *testing.T) {
	fake := &attachmentAltSQL{fileName: "旧 ALT", fileLocation: "uploads/2027/01/3.jpg"}
	newAttachmentEditSite(t, fake)

	payload := postAttachmentEdit(t, `{"id":9,"file_name":"新名称"}`)
	if payload["code"] != float64(config.StatusOK) {
		t.Fatalf("code = %v, payload=%+v", payload["code"], payload)
	}
	data := payload["data"].(map[string]any)
	if data["file_name"] != "新名称" || data["alt"] != "新名称" {
		t.Fatalf("file_name=%v alt=%v，期望均为新名称", data["file_name"], data["alt"])
	}
	if fake.fileName != "新名称" {
		t.Fatalf("落库 file_name=%s", fake.fileName)
	}
	// 截断由 BeforeSave 兜底：超长值在保存后同步给 alt。
	long := strings.Repeat("图", 300)
	payload2 := postAttachmentEdit(t, fmt.Sprintf(`{"id":9,"file_name":%s}`, strconv.Quote(long)))
	if payload2["code"] != float64(config.StatusOK) {
		t.Fatalf("code = %v, payload=%+v", payload2["code"], payload2)
	}
	data2 := payload2["data"].(map[string]any)
	want := strings.Repeat("图", 250)
	if data2["file_name"] != want || data2["alt"] != want {
		t.Fatalf("超长名称截断后 file_name/alt 应一致，得到 file_name.len=%d alt.len=%d",
			len([]rune(data2["file_name"].(string))), len([]rune(data2["alt"].(string))))
	}
}
