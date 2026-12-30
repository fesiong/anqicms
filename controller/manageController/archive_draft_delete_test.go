package manageController

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/kataras/iris/v12"
	"kandaoni.com/anqicms/config"
	"kandaoni.com/anqicms/library"
	"kandaoni.com/anqicms/model"
	"kandaoni.com/anqicms/provider"
	"kandaoni.com/anqicms/request"
)

// newArchiveDeleteTestSite 复用 provider 测试的装配方式：直接连本地站点库。
// 本地没有站点库时跳过，不阻塞其它控制器测试。
func newArchiveDeleteTestSite(t *testing.T) *provider.Website {
	t.Helper()
	// config 包在控制器包测试里把 ExecPath 定位到了 controller/ 下，读不到仓库根的
	// config.json；这里显式补一次，再走 provider 的常规装配（无配置/无站点库则跳过）。
	if config.Server.Mysql.Database == "" {
		raw, err := os.ReadFile("../../config.json")
		if err != nil {
			t.Skipf("本地无 config.json，跳过：%v", err)
		}
		if err := json.Unmarshal(raw, &config.Server); err != nil {
			t.Skipf("本地 config.json 解析失败，跳过：%v", err)
		}
	}
	dbSite, err := provider.GetDBWebsiteInfo(1)
	if err != nil {
		t.Skipf("本地无可用站点库，跳过：%v", err)
	}
	provider.InitWebsite(dbSite)
	w := provider.GetWebsite(1)
	if w == nil || w.DB == nil {
		t.Skip("站点未初始化，跳过")
	}
	w.Cache = library.InitMemoryCache()
	return w
}

func doArchiveDeleteRequest(t *testing.T, id int64) map[string]any {
	t.Helper()
	app := iris.New()
	if err := app.I18n.Load("../../locales/*/*.yml", config.LoadLocales()...); err != nil {
		t.Fatalf("load locales: %v", err)
	}
	app.I18n.SetDefault("zh-CN")
	app.Handle("POST", "/archive/delete", func(ctx iris.Context) {
		ctx.Values().Set("adminId", "1")
		ArchiveDelete(ctx)
	})
	if err := app.Build(); err != nil {
		t.Fatal(err)
	}
	body := fmt.Sprintf(`{"id":%d}`, id)
	req := httptest.NewRequest("POST", "/archive/delete", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	app.ServeHTTP(rec, req)
	var payload map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("invalid json response %q: %v", rec.Body.String(), err)
	}
	return payload
}

// 草稿（status=0）与待发布（status=2）走 /archive/delete 必须进回收站；
// 只有对回收站里的行（status=99）再次删除才彻底清理。
func TestArchiveDeleteDraftEntersRecycleBin(t *testing.T) {
	w := newArchiveDeleteTestSite(t)

	category := model.Category{
		Title:    fmt.Sprintf("回收站测试分类-%d", time.Now().UnixNano()),
		UrlToken: fmt.Sprintf("recycle-cat-%d", time.Now().UnixNano()),
		ModuleId: 1,
		Type:     config.CategoryTypeArchive,
		Status:   config.ContentStatusOK,
	}
	if err := w.DB.Create(&category).Error; err != nil {
		t.Fatalf("创建测试分类失败：%v", err)
	}
	t.Cleanup(func() {
		_ = w.DB.Unscoped().Delete(&model.Category{}, category.Id).Error
		w.DeleteCacheCategories()
	})
	w.DeleteCacheCategories()

	for _, initialStatus := range []uint{config.ContentStatusDraft, config.ContentStatusPlan} {
		t.Run(fmt.Sprintf("status=%d", initialStatus), func(t *testing.T) {
			title := fmt.Sprintf("回收站-控制器-%d", time.Now().UnixNano())
			created, err := w.SaveArchive(&request.Archive{
				Title:       title,
				Content:     "控制器回收站内容",
				CategoryId:  category.Id,
				CategoryIds: library.Ptr([]uint{category.Id}),
				Draft:       true,
			})
			if err != nil {
				t.Fatalf("新建草稿失败：%v", err)
			}
			t.Cleanup(func() {
				_ = w.DB.Unscoped().Where("id = ?", created.Id).Delete(&model.ArchiveData{}).Error
				_ = w.DB.Unscoped().Where("id = ?", created.Id).Delete(&model.ArchiveDraft{}).Error
				_ = w.DB.Unscoped().Where("id = ?", created.Id).Delete(&model.Archive{}).Error
				_ = w.DB.Unscoped().Where("log LIKE ?", "%"+title+"%").Delete(&model.AdminLog{}).Error
			})
			if initialStatus != config.ContentStatusDraft {
				if err := w.DB.Model(&model.ArchiveDraft{}).Where("id = ?", created.Id).
					UpdateColumn("status", initialStatus).Error; err != nil {
					t.Fatalf("设置初始状态失败：%v", err)
				}
			}

			// 第一次删除：进回收站，不是物理删除
			resp := doArchiveDeleteRequest(t, created.Id)
			if code, _ := resp["code"].(float64); int(code) != config.StatusOK {
				t.Fatalf("首次删除草稿应成功，响应：%v", resp)
			}
			var row model.ArchiveDraft
			if err := w.DB.Where("id = ?", created.Id).Take(&row).Error; err != nil {
				t.Fatalf("首次删除后草稿行应留在 archive_drafts（回收站）：%v", err)
			}
			if row.Status != config.ContentStatusDelete {
				t.Errorf("首次删除后 status = %d，期望 %d", row.Status, config.ContentStatusDelete)
			}
			var dataCount int64
			w.DB.Model(&model.ArchiveData{}).Where("id = ?", created.Id).Count(&dataCount)
			if dataCount != 1 {
				t.Errorf("首次删除不应清理 archive_data，实际行数 %d", dataCount)
			}

			// 第二次删除（回收站页面操作）：彻底删除
			resp = doArchiveDeleteRequest(t, created.Id)
			if code, _ := resp["code"].(float64); int(code) != config.StatusOK {
				t.Fatalf("回收站再次删除应成功，响应：%v", resp)
			}
			var left int64
			w.DB.Model(&model.ArchiveDraft{}).Where("id = ?", created.Id).Count(&left)
			if left != 0 {
				t.Errorf("回收站再次删除后草稿行应被清理，实际仍剩 %d 行", left)
			}
			w.DB.Model(&model.ArchiveData{}).Where("id = ?", created.Id).Count(&dataCount)
			if dataCount != 0 {
				t.Errorf("回收站再次删除后 archive_data 应被清理，实际仍剩 %d 行", dataCount)
			}
		})
	}
}
