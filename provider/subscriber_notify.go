package provider

import (
	"strings"

	"kandaoni.com/anqicms/model"
)

const newProductNotifiedFlag = "new_product_notified"

// TriggerNewProductNotify 在商品正式发布时通知已验证订阅用户。
// 仅对产品模块、已发布、未通知过的文档生效；异步发送并用 flag 防重发。
// 模板未开启时不打标记，避免开启后无法补发。
func (w *Website) TriggerNewProductNotify(archiveId int64) {
	if archiveId == 0 {
		return
	}
	template, exist := w.GetEmailTemplateInfo("new_product")
	if !exist || !template.Open {
		return
	}
	archive, err := w.GetArchiveById(archiveId)
	if err != nil || archive == nil {
		return
	}
	module := w.GetModuleFromCache(archive.ModuleId)
	if module == nil || module.Kind != model.ModuleKindProduct {
		return
	}
	flagStr := w.GetArchiveFlags(archive.Id)
	for _, f := range strings.Split(flagStr, ",") {
		if strings.TrimSpace(f) == newProductNotifiedFlag {
			return
		}
	}
	var flags []string
	for _, f := range strings.Split(flagStr, ",") {
		f = strings.TrimSpace(f)
		if f != "" {
			flags = append(flags, f)
		}
	}
	flags = append(flags, newProductNotifiedFlag)
	_ = w.SaveArchiveFlags(archive.Id, flags)
	go w.NotifySubscribersNewProduct(archive)
}
