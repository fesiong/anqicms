package provider

import (
	"fmt"
	"strings"
	"testing"

	"kandaoni.com/anqicms/config"
	"kandaoni.com/anqicms/model"
	"kandaoni.com/anqicms/request"
)

func TestGetRegisterAgreement(t *testing.T) {
	e := newRefundTestEnv(t)
	e.w.PluginRewrite = &config.PluginRewriteConfig{}
	e.w.PluginUser = &config.PluginUserConfig{}

	// 开关关闭：open=false，不报错
	info, err := e.w.GetRegisterAgreement()
	if err != nil || info.Open {
		t.Fatalf("closed agreement should be open=false nil err, got %+v err=%v", info, err)
	}

	// 开启但未选单页：报错
	e.w.PluginUser.RegisterAgreementOpen = true
	if _, err := e.w.GetRegisterAgreement(); err == nil {
		t.Fatalf("open with page_id=0 must fail closed")
	}

	// 单页不存在
	e.w.PluginUser.RegisterAgreementPageId = 99999
	if _, err := e.w.GetRegisterAgreement(); err == nil {
		t.Fatalf("open with missing page must fail closed")
	}

	// 类型不是单页（文章分类）
	article := &model.Category{Title: "Article Cat", Type: 1, Status: config.ContentStatusOK, UrlToken: "article-cat"}
	if err := e.w.DB.Create(article).Error; err != nil {
		t.Fatalf("create article category: %v", err)
	}
	e.w.PluginUser.RegisterAgreementPageId = article.Id
	if _, err := e.w.GetRegisterAgreement(); err == nil {
		t.Fatalf("open with non-page category must fail closed")
	}

	// 单页但已停用
	disabled := &model.Category{Title: "Disabled Page", Type: config.CategoryTypePage, Status: 0, UrlToken: "disabled-page"}
	if err := e.w.DB.Create(disabled).Error; err != nil {
		t.Fatalf("create disabled page: %v", err)
	}
	e.w.PluginUser.RegisterAgreementPageId = disabled.Id
	if _, err := e.w.GetRegisterAgreement(); err == nil {
		t.Fatalf("open with disabled page must fail closed")
	}

	// 有效单页：版本号回退 page:{id}:{updated_time}，手填版本号优先
	page := &model.Category{Title: "User Agreement", Type: config.CategoryTypePage, Status: config.ContentStatusOK, UrlToken: "agreement", UpdatedTime: 1700000000}
	if err := e.w.DB.Create(page).Error; err != nil {
		t.Fatalf("create page: %v", err)
	}
	e.w.PluginUser.RegisterAgreementPageId = page.Id
	info, err = e.w.GetRegisterAgreement()
	if err != nil {
		t.Fatalf("valid page failed: %v", err)
	}
	if !info.Open || info.PageId != page.Id || info.Title != "User Agreement" {
		t.Fatalf("unexpected info: %+v", info)
	}
	wantVersion := fmt.Sprintf("page:%d:1700000000", page.Id)
	if info.Version != wantVersion {
		t.Fatalf("fallback version=%q want %q", info.Version, wantVersion)
	}
	if !strings.HasPrefix(info.Link, "https://shop.test/") {
		t.Fatalf("link should be page url on site host, got %q", info.Link)
	}
	e.w.PluginUser.RegisterAgreementVersion = " 2026-12 "
	info, err = e.w.GetRegisterAgreement()
	if err != nil || info.Version != "2026-12" {
		t.Fatalf("manual version should take precedence, got %+v err=%v", info, err)
	}
}

func TestRegisterUserPersistsAgreedTerms(t *testing.T) {
	e := newRefundTestEnv(t)
	e.w.PluginUser = &config.PluginUserConfig{DefaultStatus: "normal"}
	req := &request.ApiRegisterRequest{
		UserName:           "agreer",
		Password:           "123456",
		Phone:              "13800000001",
		PhoneNormalized:    true,
		AgreedTermsAt:      1700000000,
		AgreedTermsVersion: "2026-12",
	}
	user, err := e.w.RegisterUser(req)
	if err != nil {
		t.Fatalf("register failed: %v", err)
	}
	var got model.User
	if err := e.w.DB.Where("`id` = ?", user.Id).Take(&got).Error; err != nil {
		t.Fatalf("reload user: %v", err)
	}
	if got.AgreedTermsAt != 1700000000 || got.AgreedTermsVersion != "2026-12" {
		t.Fatalf("agreed terms not persisted: at=%d ver=%q", got.AgreedTermsAt, got.AgreedTermsVersion)
	}
}
