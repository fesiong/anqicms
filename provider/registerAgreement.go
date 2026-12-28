package provider

import (
	"errors"
	"fmt"
	"strings"

	"kandaoni.com/anqicms/config"
)

// RegisterAgreementInfo 注册协议（单页）公开信息，供 /api/setting/system 与注册接口校验使用。
type RegisterAgreementInfo struct {
	Open    bool   `json:"open"`
	PageId  uint   `json:"page_id"`
	Title   string `json:"title"`
	Link    string `json:"link"`
	Version string `json:"version"`
}

// GetRegisterAgreement 解析当前站点的注册协议配置。
// 关闭时返回 open=false 的零值；开启但配置无效（未选单页 / 单页不存在 / 类型不是单页 / 已停用）
// 返回错误，由调用方 fail closed。版本号留空时回退 page:{id}:{updated_time}。
func (w *Website) GetRegisterAgreement() (RegisterAgreementInfo, error) {
	if w.PluginUser == nil || !w.PluginUser.RegisterAgreementOpen {
		return RegisterAgreementInfo{}, nil
	}
	pageId := w.PluginUser.RegisterAgreementPageId
	if pageId == 0 {
		return RegisterAgreementInfo{}, errors.New(w.Tr("RegisterAgreementNotConfigured"))
	}
	category, err := w.GetCategoryById(pageId)
	if err != nil || category == nil {
		return RegisterAgreementInfo{}, errors.New(w.Tr("RegisterAgreementNotConfigured"))
	}
	if category.Type != config.CategoryTypePage {
		return RegisterAgreementInfo{}, errors.New(w.Tr("RegisterAgreementNotConfigured"))
	}
	if category.Status != config.ContentStatusOK {
		return RegisterAgreementInfo{}, errors.New(w.Tr("RegisterAgreementNotConfigured"))
	}
	version := strings.TrimSpace(w.PluginUser.RegisterAgreementVersion)
	if version == "" {
		version = fmt.Sprintf("page:%d:%d", category.Id, category.UpdatedTime)
	}
	return RegisterAgreementInfo{
		Open:    true,
		PageId:  category.Id,
		Title:   category.Title,
		Link:    w.GetUrl("page", category, 0),
		Version: version,
	}, nil
}
