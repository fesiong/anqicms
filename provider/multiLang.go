package provider

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"hash/fnv"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"kandaoni.com/anqicms/config"
	"kandaoni.com/anqicms/library"
	"kandaoni.com/anqicms/library/dialect"
	"kandaoni.com/anqicms/model"
	"kandaoni.com/anqicms/request"
)

type MultiLangSyncStatus struct {
	w           *Website
	Finished    bool   `json:"finished"` // true | false
	FinishCount int64  `json:"finish_count"`
	TotalCount  int64  `json:"total_count"`
	Percent     int64  `json:"percent"` // 0-100
	Message     string `json:"message"` // current message
}

var multiLangSyncStatus *MultiLangSyncStatus

func (w *Website) GetMultiLangSyncStatus() *MultiLangSyncStatus {
	return multiLangSyncStatus
}

func (w *Website) NewMultiLangSync() (*MultiLangSyncStatus, error) {
	if multiLangSyncStatus != nil && multiLangSyncStatus.Finished == false {
		return nil, errors.New(w.Tr("TaskIsRunningPleaseWait"))
	}

	multiLangSyncStatus = &MultiLangSyncStatus{
		w:        w,
		Finished: false,
		Percent:  0,
		Message:  "",
	}

	return multiLangSyncStatus, nil
}

func (w *Website) GetMainWebsite() *Website {
	if w.ParentId > 0 {
		return GetWebsite(w.ParentId)
	}

	return w
}

func (w *Website) GetMultiLangSites(mainId uint, all bool) []config.MultiLangSite {
	// 用于读取真实的主站点ID
	if mainId == 0 {
		mainId = w.Id
	}

	mainSite := GetWebsite(mainId)
	if mainSite == nil || !mainSite.Initialed || mainSite.MultiLanguage.Open == false {
		return nil
	}

	var multiLangSites = make([]config.MultiLangSite, 0, 100)
	mainTimezone := mainSite.GetTimezone()
	// 先添加主站点
	var link string
	tmpSite := config.MultiLangSite{
		Id:           mainSite.Id,
		RootPath:     mainSite.RootPath,
		Name:         mainSite.Name,
		Status:       mainSite.Initialed,
		ParentId:     0,
		LanguageIcon: mainSite.LanguageIcon,
		Timezone:     mainTimezone,
		IsCurrent:    w.Id == mainSite.Id,
		IsMain:       true,
	}

	// more
	link = mainSite.GetUrl("", nil, 0)
	// 如果是同链接，则是一个跳转链接
	if mainSite.MultiLanguage.Type == config.MultiLangTypeSame {
		if strings.Contains(link, "?") {
			link = link + "&lang=" + mainSite.System.Language
		} else {
			link += "?lang=" + mainSite.System.Language
		}
	}
	tmpSite.Link = link
	tmpSite.LanguageEmoji = library.GetLanguageIcon(mainSite.System.Language)
	tmpSite.LanguageName = library.GetLanguageName(mainSite.System.Language)
	tmpSite.Language = mainSite.System.Language
	tmpSite.BaseUrl = mainSite.System.BaseUrl
	if mainSite.System.FrontUrl != "" {
		tmpSite.BaseUrl = mainSite.System.FrontUrl
	}
	// end

	multiLangSites = append(multiLangSites, tmpSite)
	// 继续添加子站点
	if mainSite.MultiLanguage.SiteType == config.MultiLangSiteTypeMulti {
		allSites := GetWebsites()
		for i := range allSites {
			if allSites[i].ParentId == mainId {
				if allSites[i].Initialed != true && !all {
					// 如果不是获取全部，则跳过那些不正确的站点
					continue
				}
				subSite := config.MultiLangSite{
					Id:           allSites[i].Id,
					RootPath:     allSites[i].RootPath,
					Name:         allSites[i].Name,
					Status:       allSites[i].Initialed,
					ParentId:     allSites[i].ParentId,
					LanguageIcon: allSites[i].LanguageIcon,
					Timezone:     allSites[i].GetTimezone(),
					IsMain:       false,
					IsCurrent:    w.Id == allSites[i].Id,
					ErrorMsg:     allSites[i].ErrorMsg,
				}
				if allSites[i].Initialed {
					link = allSites[i].GetUrl("", nil, 0)
					// 如果是同链接，则是一个跳转链接
					if mainSite.MultiLanguage.Type == config.MultiLangTypeSame {
						if strings.Contains(link, "?") {
							link = link + "&lang=" + allSites[i].System.Language
						} else {
							link += "?lang=" + allSites[i].System.Language
						}
					}
					subSite.Link = link
					subSite.LanguageEmoji = library.GetLanguageIcon(allSites[i].System.Language)
					subSite.LanguageName = library.GetLanguageName(allSites[i].System.Language)
					subSite.Language = allSites[i].System.Language
					subSite.BaseUrl = allSites[i].System.BaseUrl
					if allSites[i].System.FrontUrl != "" {
						subSite.BaseUrl = allSites[i].System.FrontUrl
					}
				}
				multiLangSites = append(multiLangSites, subSite)
			}
		}
	} else {
		// single 模式
		for i := range mainSite.MultiLanguage.SubSites {
			subTimezone := mainTimezone
			if tz := strings.TrimSpace(mainSite.MultiLanguage.SubSites[i].Timezone); tz != "" {
				if name, err := NormalizeTimezone(tz); err == nil {
					subTimezone = name
				}
			}
			subSite := config.MultiLangSite{
				Id:           mainSite.MultiLanguage.SubSites[i].Id,
				RootPath:     mainSite.RootPath,
				Name:         mainSite.MultiLanguage.SubSites[i].LanguageName,
				Status:       true,
				ParentId:     mainId,
				LanguageIcon: mainSite.MultiLanguage.SubSites[i].LanguageIcon,
				Timezone:     subTimezone,
				IsCurrent:    w.Id == mainSite.MultiLanguage.SubSites[i].Id,
				IsMain:       false,
				Language:     mainSite.MultiLanguage.SubSites[i].Language,
				BaseUrl:      mainSite.MultiLanguage.SubSites[i].BaseUrl,
			}
			var link string
			if mainSite.MultiLanguage.Type == config.MultiLangTypeDomain {
				link = subSite.BaseUrl + "/"
			} else if mainSite.MultiLanguage.Type == config.MultiLangTypeDirectory {
				frontUrl := mainSite.System.BaseUrl
				if mainSite.System.FrontUrl != "" {
					frontUrl = mainSite.System.FrontUrl
				}
				link = frontUrl + "/" + subSite.Language + "/"
			} else if mainSite.MultiLanguage.Type == config.MultiLangTypeSame {
				link += mainSite.GetUrl("", nil, 0) + "?lang=" + subSite.Language
			}
			subSite.Link = link
			subSite.LanguageEmoji = library.GetLanguageIcon(subSite.Language)
			subSite.LanguageName = library.GetLanguageName(subSite.Language)
			subSite.Name = subSite.LanguageName

			multiLangSites = append(multiLangSites, subSite)
		}
	}

	return multiLangSites
}

func (w *Website) GetMultiLangValidSites(mainId uint) []config.MultiLangSite {
	var sites []config.MultiLangSite
	values := websites.Values()
	// 排除所有的主站点
	// 排除所有的主站点以及其他主站点的子站点
	var parentMap = map[uint]struct{}{}
	for i := range values {
		if values[i].ParentId > 0 {
			parentMap[values[i].ParentId] = struct{}{}
		}
	}
	for i := range values {
		// 排除其他主站点的子站点
		if values[i].ParentId > 0 && values[i].ParentId != mainId {
			continue
		}
		// 排除主站点
		if _, ok := parentMap[values[i].Id]; ok {
			continue
		}
		// 排除不可用的站点
		if !values[i].Initialed {
			continue
		}
		// 剩下是可用的
		sites = append(sites, config.MultiLangSite{
			Id:       values[i].Id,
			ParentId: values[i].ParentId,
			RootPath: values[i].RootPath,
			Name:     values[i].Name,
			Status:   values[i].Initialed,
			Language: values[i].System.Language,
			BaseUrl:  values[i].System.BaseUrl,
		})
	}

	return sites
}

// RemoveMultiLangSite 移除一个多语言子站点。
//
// 为什么要显式判存在：`db.Model(&Website{}).Where("id = ?", id).Update(...)`
// 对不存在的 id 是**0 行受影响但不报错**（GORM 只在 SQL 出错时返回 error），
// 而 `MultiLanguage.RemoveSite` 是内存切片操作、找不到也什么都不做。
// 于是 `siteId=999999` 会「删除成功」地返回 nil，控制器照样回「删除成功」——
// 调用方以为子站已移除，实际什么都没发生（实测 MCP 侧就撞到这个）。
//
// 查不到就明确报错：一次失败的删除只是没生效（可重试），
// 假成功则会让调用方以为配置已改而继续往下走。
func (w *Website) RemoveMultiLangSite(siteId uint, lang string) error {
	if siteId > 0 {
		db := GetDefaultDB()
		// 先确认子站真实存在，再动 parent_id。
		var exist int64
		if err := db.Model(&model.Website{}).Where("id = ?", siteId).Count(&exist).Error; err != nil {
			return err
		}
		if exist == 0 {
			return fmt.Errorf("多语言子站 id=%d 不存在，未做任何修改", siteId)
		}
		// 先移除parentId
		if err := db.Model(&model.Website{}).Where("id = ?", siteId).Update("parent_id", 0).Error; err != nil {
			return err
		}
		// 修改运行中的状态
		targetSite := GetWebsite(siteId)
		if targetSite != nil {
			// 移除当前语言
			mainSite := GetWebsite(siteId)
			mainSite.MultiLanguage.RemoveSite(siteId, lang)

			targetSite.ParentId = 0
		}
	}
	// 移除语言
	w.MultiLanguage.RemoveSite(siteId, lang)
	// 更新setting
	_ = w.SaveSettingValue(MultiLangSettingKey, w.MultiLanguage)
	// todo

	return nil
}

func (w *Website) SaveMultiLangSite(req *request.PluginMultiLangSiteRequest) error {
	db := GetDefaultDB()
	// 语言不能重复，除other外
	mainDBSite, err := GetDBWebsiteInfo(req.ParentId)
	if err != nil {
		return err
	}
	mainSite := GetWebsite(req.ParentId)
	if mainSite == nil {
		mainSite = w
	}
	reqTimezone := strings.TrimSpace(req.Timezone)

	// 不允许和主站点相同
	if req.Id == req.ParentId {
		normalizedTz := ""
		if reqTimezone != "" {
			normalizedTz, err = NormalizeTimezone(reqTimezone)
			if err != nil {
				return errors.New(w.Tr("InvalidTimezone"))
			}
		}
		// 只能修改language_icon
		err = db.Model(&model.Website{}).Where("id = ?", req.Id).UpdateColumns(map[string]interface{}{
			"language_icon": req.LanguageIcon,
		}).Error
		if err != nil {
			return err
		}
		w.LanguageIcon = req.LanguageIcon
		// 主站点也是语言站点之一：在这里改时区等价于系统设置的时区修改，立即全局生效并清缓存。
		if normalizedTz != "" && mainSite != nil && mainSite.System != nil && mainSite.System.Timezone != normalizedTz {
			oldTz := mainSite.System.Timezone
			mainSite.System.Timezone = normalizedTz
			if err = mainSite.SaveSettingValue(SystemSettingKey, mainSite.System); err != nil {
				mainSite.System.Timezone = oldTz
				return err
			}
			if applyErr := ApplyTimezone(normalizedTz); applyErr != nil {
				log.Printf("site %d: apply timezone %q failed: %v", mainSite.Id, normalizedTz, applyErr)
			}
			mainSite.RemoveHtmlCache()
			mainSite.DeleteMultiLangCacheAll()
		} else if normalizedTz != "" {
			_ = ApplyTimezone(normalizedTz)
		}
		return nil
	}
	if req.Language != "other" {
		if req.Language == mainDBSite.Language {
			return errors.New(w.Tr("ErrorLanguageDuplicate"))
		}
		// 先获取所有的子站点
		sites := w.GetMultiLangSites(w.ParentId, true)
		for _, site := range sites {
			if site.Language == req.Language && site.Id != req.Id {
				return errors.New(w.Tr("ErrorLanguageDuplicate"))
			}
		}
	}
	// 仅主站点模式下每个语言站点单独存时区；multi 模式各语言是独立站点，各自走系统设置。
	timezone := reqTimezone
	if w.MultiLanguage.SiteType != config.MultiLangSiteTypeMulti {
		if timezone == "" && mainSite != nil && mainSite.MultiLanguage != nil {
			// 兼容未携带 timezone 的旧调用：保留已有配置，新建则跟随主站点时区。
			for i := range mainSite.MultiLanguage.SubSites {
				sub := mainSite.MultiLanguage.SubSites[i]
				if (req.Id > 0 && sub.Id == req.Id) || (req.Language != "" && sub.Language == req.Language) {
					timezone = strings.TrimSpace(sub.Timezone)
					break
				}
			}
		}
		if timezone == "" && mainSite != nil && mainSite.System != nil {
			timezone = strings.TrimSpace(mainSite.System.Timezone)
		}
		if timezone == "" {
			timezone = DefaultTimezone
		}
		normalizedTz, tzErr := NormalizeTimezone(timezone)
		if tzErr != nil {
			return errors.New(w.Tr("InvalidTimezone"))
		}
		timezone = normalizedTz
	}
	var targetSite *Website
	if w.MultiLanguage.SiteType == config.MultiLangSiteTypeMulti {
		// 设置语言
		targetSite = GetWebsite(req.Id)
		if targetSite == nil || targetSite.DB == nil {
			return errors.New(w.Tr("SiteDoesNotExist"))
		}
		targetDbSite, err := GetDBWebsiteInfo(req.Id)
		if err != nil {
			return err
		}
		err = db.Model(&model.Website{}).Where("id = ?", req.Id).UpdateColumns(map[string]interface{}{
			"parent_id":     req.ParentId,
			"language_icon": req.LanguageIcon,
		}).Error
		if err != nil {
			return err
		}
		// 如果原来的parentId和当前不一致，则修改sync_time
		if targetDbSite.ParentId != req.ParentId {
			// 修改sync_time
			db.Model(&model.Website{}).Where("id = ?", req.Id).UpdateColumn("sync_time", 0)
		}
		var baseUrl string
		if w.MultiLanguage.Type == config.MultiLangTypeDirectory {
			frontUrl := w.System.BaseUrl
			if w.System.FrontUrl != "" {
				frontUrl = w.System.FrontUrl
			}
			baseUrl = frontUrl + "/" + req.Language
		} else if w.MultiLanguage.Type == config.MultiLangTypeSame {
			baseUrl = w.System.BaseUrl
		}
		targetSite.PluginStorage.StorageUrl = baseUrl

		targetSite.ParentId = req.ParentId
		targetSite.LanguageIcon = req.LanguageIcon
		targetSite.System.Language = req.Language
		err = targetSite.SaveSettingValue(SystemSettingKey, targetSite.System)
		if err != nil {
			return err
		}
	} else {
		targetSite = &Website{
			Id:           req.Id,
			ParentId:     req.ParentId,
			LanguageIcon: req.LanguageIcon,
			System: &config.SystemConfig{
				Language: req.Language,
				BaseUrl:  req.BaseUrl,
				Timezone: timezone,
			},
		}
	}
	oldTimezone := ""
	if mainSite != nil && mainSite.MultiLanguage != nil {
		for i := range mainSite.MultiLanguage.SubSites {
			sub := mainSite.MultiLanguage.SubSites[i]
			if (req.Id > 0 && sub.Id == req.Id) || (req.Language != "" && sub.Language == req.Language) {
				oldTimezone = strings.TrimSpace(sub.Timezone)
				break
			}
		}
	}
	// 加入到语言列表
	langSite := config.MultiLangSite{
		Id:           targetSite.Id,
		Language:     targetSite.System.Language,
		BaseUrl:      targetSite.System.BaseUrl,
		LanguageIcon: targetSite.LanguageIcon,
	}
	if timezone != "" {
		langSite.Timezone = timezone
	}
	mainSite.MultiLanguage.SaveSite(langSite)
	// 更新setting
	if err = w.SaveSettingValue(MultiLangSettingKey, mainSite.MultiLanguage); err != nil {
		return err
	}
	// 时区变化后该语言已翻译的页面与主站缓存里的日期都可能过期，清掉对应缓存。
	if langSite.Timezone != "" && langSite.Timezone != oldTimezone {
		if req.Language != "" {
			mainSite.DeleteMultiLangCacheForLanguage(req.Language)
		}
		mainSite.RemoveHtmlCache()
	}

	return nil
}

// SyncMultiLangSiteContent 同步的内容有：modules categories tags archives
// 同步的时候，不同步进行翻译，如果启用了自动翻译，则添加到翻译的计划任务中
func (ms *MultiLangSyncStatus) SyncMultiLangSiteContent(req *request.PluginMultiLangSiteSyncRequest) error {
	ms.Percent = 0
	defer func() {
		ms.FinishCount = ms.TotalCount
		ms.Finished = true
		time.AfterFunc(3*time.Second, func() {
			if ms.Finished {
				multiLangSyncStatus = nil
			}
		})
	}()

	targetSite := GetWebsite(req.Id)
	if targetSite == nil || targetSite.Initialed == false {
		ms.Message = ms.w.Tr("SiteNotInitialized")
		return errors.New(ms.w.Tr("SiteNotInitialized"))
	}
	targetDbSite, err := GetDBWebsiteInfo(req.Id)
	if err != nil {
		ms.Message = ms.w.Tr("SiteNotInitialized")
		return err
	}
	mainSite := GetWebsite(req.ParentId)
	if mainSite == nil || targetSite.Initialed == false {
		ms.Message = ms.w.Tr("SiteNotInitialized")
		return errors.New(ms.w.Tr("SiteNotInitialized"))
	}

	log.Println("start to sync content")

	var startId int64 = 0
	var limitSize = 5000
	if targetDbSite.SyncTime == 0 {
		req.Focus = true
	}
	// 如果没同步过，或使用强制同步，则同步所有，否则只同步新增的
	var total int64
	mainSite.DB.Model(&model.Module{}).Count(&total)
	ms.TotalCount += total
	mainSite.DB.Model(&model.NavType{}).Count(&total)
	ms.TotalCount += total
	mainSite.DB.Model(&model.Nav{}).Count(&total)
	ms.TotalCount += total
	mainSite.DB.Model(&model.Attachment{}).Count(&total)
	ms.TotalCount += total
	mainSite.DB.Model(&model.Category{}).Count(&total)
	ms.TotalCount += total
	mainSite.DB.Model(&model.Tag{}).Count(&total)
	ms.TotalCount += total
	mainSite.DB.Model(&model.ArchiveData{}).Count(&total)
	ms.TotalCount += total
	mainSite.DB.Model(&model.Archive{}).Count(&total)
	ms.TotalCount += total
	mainSite.DB.Model(&model.TagData{}).Count(&total)
	ms.TotalCount += total
	mainSite.DB.Model(&model.ArchiveCategory{}).Count(&total)
	ms.TotalCount += total
	mainSite.DB.Model(&model.ArchiveFlag{}).Count(&total)
	ms.TotalCount += total
	mainSite.DB.Model(&model.ArchiveRelation{}).Count(&total)
	ms.TotalCount += total

	// 先同步模型
	startId = 0
	if !req.Focus {
		targetSite.DB.Model(&model.Module{}).Order("id DESC").Pluck("id", &startId)
	}
	var modules []model.Module
	mainSite.DB.Model(&model.Module{}).Where("id > ?", startId).Order("id ASC").Find(&modules)
	for _, module := range modules {
		log.Println("sync module", module.Id)
		ms.FinishCount++
		ms.Percent = ms.FinishCount * 100 / ms.TotalCount
		ms.Message = ms.w.Tr("Syncing%s:%s", "module", module.Title)
		// 保存到目标站点
		targetSite.DB.Save(&module)
		// 自动翻译
		if mainSite.MultiLanguage.AutoTranslate {
			ms.FinishCount++
			ms.TotalCount++
			ms.Percent = ms.FinishCount * 100 / ms.TotalCount
			ms.Message = ms.w.Tr("Translating%s:%s", "Module", module.Title)
			transReq := &AnqiTranslateTextRequest{
				Text: []string{
					module.Title,       // 0
					module.Description, // 1
					module.Keywords,    // 2
				},
				Language:   mainSite.System.Language,
				ToLanguage: targetSite.System.Language,
			}
			res, err := mainSite.AnqiTranslateString(transReq)
			if err == nil {
				// 只处理成功的结果
				err = targetSite.DB.Model(&module).UpdateColumns(map[string]interface{}{
					"title":       res.Text[0],
					"description": res.Text[1],
					"keywords":    res.Text[2],
				}).Error
				log.Println("translate err", err)
			}
		}
	}
	// 同步导航
	startId = 0
	if !req.Focus {
		targetSite.DB.Model(&model.NavType{}).Order("id DESC").Pluck("id", &startId)
	}
	var navTypes []model.NavType
	mainSite.DB.Model(&model.NavType{}).Where("id > ?", startId).Order("id ASC").Find(&navTypes)
	for _, navType := range navTypes {
		log.Println("sync navtype", navType.Id)
		ms.FinishCount++
		ms.Percent = ms.FinishCount * 100 / ms.TotalCount
		ms.Message = ms.w.Tr("Syncing%s:%s", "Nav Type", navType.Title)
		targetSite.DB.Save(&navType)
	}
	startId = 0
	if !req.Focus {
		targetSite.DB.Model(&model.Nav{}).Order("id DESC").Pluck("id", &startId)
	}
	var navs []model.Nav
	mainSite.DB.Model(&model.Nav{}).Where("id > ?", startId).Order("id ASC").Find(&navs)
	for _, nav := range navs {
		log.Println("sync navs", nav.Id)
		ms.FinishCount++
		ms.Percent = ms.FinishCount * 100 / ms.TotalCount
		ms.Message = ms.w.Tr("Syncing%s:%s", "Nav", nav.Title)
		targetSite.DB.Save(&nav)
		// 自动翻译
		if mainSite.MultiLanguage.AutoTranslate {
			ms.FinishCount++
			ms.TotalCount++
			ms.Percent = ms.FinishCount * 100 / ms.TotalCount
			ms.Message = ms.w.Tr("Translating%s:%s", "Nav", nav.Title)
			transReq := &AnqiTranslateTextRequest{
				Text: []string{
					nav.Title,       // 0
					nav.Description, // 1
					nav.SubTitle,    // 2
				},
				Language:   mainSite.System.Language,
				ToLanguage: targetSite.System.Language,
			}
			res, err := mainSite.AnqiTranslateString(transReq)
			if err == nil {
				// 只处理成功的结果
				targetSite.DB.Model(&nav).UpdateColumns(map[string]interface{}{
					"title":       res.Text[0],
					"description": res.Text[1],
					"sub_title":   res.Text[2],
				})
			}
		}
	}
	// 同步图片资源x
	// attachment 的复制处理
	isCopied := false
	if targetSite.PluginStorage.StorageType == config.StorageTypeLocal && req.Focus {
		isCopied = true
		// 采用复制的形式,全量复制
		_ = library.CopyDir(targetSite.PublicPath+"uploads", mainSite.PublicPath+"uploads")
	}
	startId = 0
	if !req.Focus {
		targetSite.DB.Model(&model.Attachment{}).Order("id DESC").Pluck("id", &startId)
	}
	for {
		var attachments []model.Attachment
		mainSite.DB.Model(&model.Attachment{}).Where("id > ?", startId).Limit(limitSize).Order("id ASC").Find(&attachments)
		if len(attachments) == 0 {
			break
		}
		startId = int64(attachments[len(attachments)-1].Id)
		for _, attachment := range attachments {
			log.Println("sync attachment", attachment.Id)
			ms.FinishCount++
			ms.Percent = ms.FinishCount * 100 / ms.TotalCount
			ms.Message = ms.w.Tr("Syncing%s:%s", "Attachment", attachment.FileName)
			// 如果是本地图片，则采用复制，如果是远程图片，则采用上传
			if targetSite.PluginStorage.StorageType == config.StorageTypeLocal {
				// 采用复制的形式
				if !isCopied && attachment.FileLocation != "" {
					// 增量的在这里复制
					// 还需要复制图片
					// 复制图片，只支持本地图片复制
					logoPath := mainSite.PublicPath + strings.TrimPrefix(attachment.FileLocation, "/")
					destPath := targetSite.PublicPath + strings.TrimPrefix(attachment.FileLocation, "/")
					_, _ = library.CopyFile(destPath, logoPath)
					// 复制 thumb
					paths, fileName := filepath.Split(attachment.FileLocation)
					thumbLocation := paths + "thumb_" + fileName
					thumbPath := mainSite.PublicPath + strings.TrimPrefix(thumbLocation, "/")
					destThumbPath := targetSite.PublicPath + strings.TrimPrefix(thumbLocation, "/")
					_, _ = library.CopyFile(destThumbPath, thumbPath)
				}
				targetSite.DB.Save(&attachment)
			} else if attachment.FileLocation != "" {
				// 复制图片，只支持本地图片复制
				logoPath := mainSite.PublicPath + strings.TrimPrefix(attachment.FileLocation, "/")
				logoBuf, err := os.ReadFile(logoPath)
				if err == nil {
					_, err = targetSite.UploadFile(attachment.FileLocation, bytes.NewReader(logoBuf))
				}
				// 复制 thumb
				paths, fileName := filepath.Split(attachment.FileLocation)
				thumbLocation := paths + "thumb_" + fileName
				thumbPath := mainSite.PublicPath + strings.TrimPrefix(thumbLocation, "/")
				thumbBuf, err := os.ReadFile(thumbPath)
				if err == nil {
					_, err = targetSite.UploadFile(thumbLocation, bytes.NewReader(thumbBuf))
				}
			}
		}
	}
	// 同步分类
	startId = 0
	if !req.Focus {
		targetSite.DB.Model(&model.Category{}).Order("id DESC").Pluck("id", &startId)
	}
	var categories []model.Category
	mainSite.DB.Model(&model.Category{}).Where("id > ?", startId).Order("id ASC").Find(&categories)
	for _, category := range categories {
		log.Println("sync category", category.Id)
		ms.FinishCount++
		ms.Percent = ms.FinishCount * 100 / ms.TotalCount
		ms.Message = ms.w.Tr("Syncing%s:%s", "Category", category.Title)
		targetSite.DB.Save(&category)
		// 自动翻译
		if mainSite.MultiLanguage.AutoTranslate {
			ms.FinishCount++
			ms.TotalCount++
			ms.Percent = ms.FinishCount * 100 / ms.TotalCount
			ms.Message = ms.w.Tr("Translating%s:%s", "Category", category.Title)
			transReq := &AnqiTranslateTextRequest{
				Text: []string{
					category.Title,       // 0
					category.Description, // 1
					category.Keywords,    // 2
					category.Content,     // 3
				},
				Language:   mainSite.System.Language,
				ToLanguage: targetSite.System.Language,
			}
			res, err := mainSite.AnqiTranslateString(transReq)
			if err == nil {
				// 只处理成功的结果
				targetSite.DB.Model(&category).UpdateColumns(map[string]interface{}{
					"title":       res.Text[0],
					"description": res.Text[1],
					"keywords":    res.Text[2],
					"content":     res.Text[3],
				})
			}
		}
	}
	// 同步标签
	startId = 0
	if !req.Focus {
		targetSite.DB.Model(&model.Tag{}).Order("id DESC").Pluck("id", &startId)
	}
	for {
		var tags []model.Tag
		mainSite.DB.Model(&model.Tag{}).Where("id > ?", startId).Limit(limitSize).Order("id ASC").Find(&tags)
		if len(tags) == 0 {
			break
		}
		startId = int64(tags[len(tags)-1].Id)
		for _, tag := range tags {
			log.Println("sync tag", tag.Id)
			ms.FinishCount++
			ms.Percent = ms.FinishCount * 100 / ms.TotalCount
			ms.Message = ms.w.Tr("Syncing%s:%s", "Tag", tag.Title)
			targetSite.DB.Save(&tag)
			// tag Content
			tagContent, err := mainSite.GetTagContentById(tag.Id)
			if err == nil {
				targetSite.DB.Save(&tagContent)
			}
			// 自动翻译
			if mainSite.MultiLanguage.AutoTranslate {
				ms.FinishCount++
				ms.TotalCount++
				ms.Percent = ms.FinishCount * 100 / ms.TotalCount
				ms.Message = ms.w.Tr("Translating%s:%s", "Tag", tag.Title)
				var content string
				if tagContent != nil {
					content = tagContent.Content
				}
				transReq := &AnqiTranslateTextRequest{
					Text: []string{
						tag.Title,       // 0
						tag.Description, // 1
						tag.Keywords,    // 2
						content,         // 3
					},
					Language:   mainSite.System.Language,
					ToLanguage: targetSite.System.Language,
				}
				res, err := mainSite.AnqiTranslateString(transReq)
				if err == nil {
					// 只处理成功的结果
					targetSite.DB.Model(&tag).UpdateColumns(map[string]interface{}{
						"title":       res.Text[0],
						"description": res.Text[1],
						"keywords":    res.Text[2],
					})
					if res.Text[3] != "" {
						targetSite.DB.Model(&model.TagContent{}).Where("id = ?", tag.Id).UpdateColumn("content", res.Text[3])
					}
				}
			}
		}
	}

	// 同步文章，以及文章的附表
	startId = 0
	if !req.Focus {
		// 以 archives 为准
		targetSite.DB.Model(&model.Archive{}).Order("id DESC").Pluck("id", &startId)
	}
	for {
		var archiveData []model.ArchiveData
		mainSite.DB.Model(&model.ArchiveData{}).Where("id > ?", startId).Limit(limitSize).Order("id ASC").Find(&archiveData)
		if len(archiveData) == 0 {
			break
		}
		startId = archiveData[len(archiveData)-1].Id
		for _, archive := range archiveData {
			log.Println("sync arcdata", archive.Id)
			ms.FinishCount++
			ms.Percent = ms.FinishCount * 100 / ms.TotalCount
			ms.Message = ms.w.Tr("Syncing%s:%s", "Archive Data", strconv.Itoa(int(archive.Id)))
			targetSite.DB.Save(&archive)
		}
	}

	for _, module := range modules {
		if len(module.Fields) > 0 {
			module.Migrate(targetSite.DB, module.TableName, false)
			startId = 0
			if !req.Focus {
				// 以 archives 为准
				targetSite.DB.Model(&model.Archive{}).Order("id DESC").Pluck("id", &startId)
			}
			for {
				var extraData []map[string]interface{}
				mainSite.DB.Table(module.TableName).Where("id > ?", startId).Limit(limitSize).Order("id ASC").Scan(&extraData)
				if len(extraData) == 0 {
					break
				}
				tmpId, _ := strconv.Atoi(fmt.Sprint(extraData[len(extraData)-1]["id"]))
				if tmpId == 0 {
					break
				}
				ms.TotalCount += int64(len(extraData))
				startId = int64(tmpId)
				for _, data := range extraData {
					log.Println("sync extra", data)
					ms.FinishCount++
					ms.Percent = ms.FinishCount * 100 / ms.TotalCount
					ms.Message = ms.w.Tr("Syncing%s:%s", "Archive Extra", tmpId)
					targetSite.DB.Table(module.TableName).Create(&data)
					// 自动翻译
					dataId, _ := strconv.Atoi(fmt.Sprint(data["id"]))
					if mainSite.MultiLanguage.AutoTranslate {
						ms.FinishCount++
						ms.TotalCount++
						ms.Percent = ms.FinishCount * 100 / ms.TotalCount
						ms.Message = ms.w.Tr("Translating%s:%s", "Archive Extra", dataId)
						var texts []string
						var textKeys []string
						for fk, field := range data {
							if fk == "id" {
								continue
							}
							val, ok := field.(string)
							if ok && val != "" {
								texts = append(texts, val)
								textKeys = append(textKeys, fk)
							}
						}
						if len(texts) > 0 {
							transReq := &AnqiTranslateTextRequest{
								Text:       texts,
								Language:   mainSite.System.Language,
								ToLanguage: targetSite.System.Language,
							}
							res, err := mainSite.AnqiTranslateString(transReq)
							if err == nil {
								// 只处理成功的结果
								// 还原
								var updated = map[string]interface{}{}
								for i, textKey := range textKeys {
									updated[textKey] = res.Text[i]
								}
								targetSite.DB.Table(module.TableName).Where("id = ?", dataId).UpdateColumns(updated)
							}
						}
					}
				}
			}
		}
	}

	startId = 0
	if !req.Focus {
		targetSite.DB.Model(&model.Archive{}).Order("id DESC").Pluck("id", &startId)
	}
	for {
		var archives []model.Archive
		mainSite.DB.Model(&model.Archive{}).Where("id > ?", startId).Limit(limitSize).Order("id ASC").Find(&archives)
		if len(archives) == 0 {
			break
		}
		startId = archives[len(archives)-1].Id
		for _, archive := range archives {
			log.Println("sync archive", archive.Id)
			ms.FinishCount++
			ms.Percent = ms.FinishCount * 100 / ms.TotalCount
			ms.Message = ms.w.Tr("Syncing%s:%s", "Archive", archive.Title)
			targetSite.DB.Save(&archive)
			// 自动翻译
			if mainSite.MultiLanguage.AutoTranslate {
				// 文章的翻译，使用另一个接口
				// 读取 data
				archiveData, err := targetSite.GetArchiveDataById(archive.Id)
				if err != nil {
					continue
				}
				transReq := &AnqiTranslateTextRequest{
					Text: []string{
						archive.Title,       // 0
						archive.Description, // 1
						archive.Keywords,    // 2
						archiveData.Content, // 3
					},
					Language:   mainSite.System.Language,
					ToLanguage: targetSite.System.Language,
				}
				result, err := mainSite.AnqiTranslateString(transReq)
				if err != nil {
					continue
				}
				// 更新文档
				archive.Title = result.Text[0]
				archive.Description = result.Text[1]
				archive.Keywords = result.Text[2]
				targetSite.DB.Model(&archive).UpdateColumns(map[string]interface{}{
					"title":       archive.Title,
					"description": archive.Description,
					"keywords":    archive.Keywords,
				})
				// 再保存内容
				archiveData.Content = result.Text[3]
				targetSite.DB.Model(archiveData).UpdateColumns(map[string]interface{}{
					"content": archiveData.Content,
				})
			}
		}
	}

	startId = 0
	if !req.Focus {
		targetSite.DB.Model(&model.TagData{}).Order("id DESC").Pluck("id", &startId)
	}
	for {
		var tagData []model.TagData
		mainSite.DB.Model(&model.TagData{}).Where("id > ?", startId).Limit(limitSize).Order("id ASC").Find(&tagData)
		if len(tagData) == 0 {
			break
		}
		startId = int64(tagData[len(tagData)-1].Id)
		for _, tag := range tagData {
			log.Println("sync tagdata", tag.Id)
			ms.FinishCount++
			ms.Percent = ms.FinishCount * 100 / ms.TotalCount
			ms.Message = ms.w.Tr("Syncing%s:%s", "Tag Data", strconv.Itoa(int(tag.Id)))
			targetSite.DB.Save(&tag)
		}
	}

	startId = 0
	if !req.Focus {
		targetSite.DB.Model(&model.ArchiveCategory{}).Order("id DESC").Pluck("id", &startId)
	}
	for {
		var archiveCategories []model.ArchiveCategory
		mainSite.DB.Model(&model.ArchiveCategory{}).Where("id > ?", startId).Limit(limitSize).Order("id ASC").Find(&archiveCategories)
		if len(archiveCategories) == 0 {
			break
		}
		startId = archiveCategories[len(archiveCategories)-1].Id
		for _, archiveCategory := range archiveCategories {
			log.Println("sync arccate", archiveCategory.Id)
			ms.FinishCount++
			ms.Percent = ms.FinishCount * 100 / ms.TotalCount
			ms.Message = ms.w.Tr("Syncing%s:%s", "Archive Category", strconv.Itoa(int(archiveCategory.Id)))
			targetSite.DB.Save(&archiveCategory)
		}
	}

	startId = 0
	if !req.Focus {
		targetSite.DB.Model(&model.ArchiveFlag{}).Order("id DESC").Pluck("id", &startId)
	}
	for {
		var archiveFlags []model.ArchiveFlag
		mainSite.DB.Model(&model.ArchiveFlag{}).Where("id > ?", startId).Limit(limitSize).Order("id ASC").Find(&archiveFlags)
		if len(archiveFlags) == 0 {
			break
		}
		startId = archiveFlags[len(archiveFlags)-1].Id
		for _, archiveFlag := range archiveFlags {
			log.Println("sync arcflag", archiveFlag.Id)
			ms.FinishCount++
			ms.Percent = ms.FinishCount * 100 / ms.TotalCount
			ms.Message = ms.w.Tr("Syncing%s:%s", "Archive Flag", strconv.Itoa(int(archiveFlag.Id)))
			targetSite.DB.Save(&archiveFlag)
		}
	}
	startId = 0
	if !req.Focus {
		targetSite.DB.Model(&model.ArchiveRelation{}).Order("id DESC").Pluck("id", &startId)
	}
	for {
		var archiveRelations []model.ArchiveRelation
		mainSite.DB.Model(&model.ArchiveRelation{}).Where("id > ?", startId).Limit(limitSize).Order("id ASC").Find(&archiveRelations)
		if len(archiveRelations) == 0 {
			break
		}
		startId = archiveRelations[len(archiveRelations)-1].Id
		for _, archiveRelation := range archiveRelations {
			log.Println("sync arcrelation", archiveRelation.Id)
			ms.FinishCount++
			ms.Percent = ms.FinishCount * 100 / ms.TotalCount
			ms.Message = ms.w.Tr("Syncing%s:%s", "Archive Relation", strconv.Itoa(int(archiveRelation.Id)))
			targetSite.DB.Save(&archiveRelation)
		}
	}

	// PostgreSQL：上面按原 ID 写入目标站（模块/导航/附件/分类/标签/文档关系等，
	// Save 对目标站不存在的行会显式带 ID INSERT），serial 序列不会自动前移。
	// 不补的话子站之后第一次新建分类/标签等就会撞主键。MySQL 为 no-op。
	if targetSite.DB != nil {
		if err := dialect.SyncSerialSequences(targetSite.DB); err != nil {
			log.Printf("同步 PostgreSQL 自增序列失败：%v", err)
		}
	}
	// 记录同步时间
	GetDefaultDB().Model(targetDbSite).Update("sync_time", time.Now().Unix())
	// 同步完成后，还需要进行缓存更新
	targetSite.DeleteCache()
	log.Println("finished synced content")

	return nil
}

func (w *Website) GetTextLogs(toLanguage string) []*model.TranslateTextLog {
	var textLogs []*model.TranslateTextLog
	cacheKey := "translate-texts-" + toLanguage
	err := w.Cache.Get(cacheKey, &textLogs)
	if err != nil {
		w.DB.Model(&model.TranslateTextLog{}).Select("to_language", "text", "translated").Where("to_language = ?", toLanguage).Order("id desc").Limit(10000).Find(&textLogs)
		w.Cache.Set(cacheKey, textLogs, 600)
	}

	return textLogs
}

// multiLangLockStripeCount 是翻译锁的分片数量。
//
// 原来每个 (uri, lang) 在 sync.Map 里各保存一把 Mutex，且从不回收：
// 任意 URL（含带随机 query 的 404 路径、爬虫探测路径）都会永久留下一个条目，
// 长跑进程的内存随访问过的 URI 数量线性增长。分片锁把上限固定为常量，
// 代价只是不同页面偶尔争用同一把锁（256 片对翻译这种低频写足够）。
const multiLangLockStripeCount = 256

var multiLangLockStripes [multiLangLockStripeCount]sync.Mutex

// multiLangLockFor 返回某页面在固定分片里的锁。同一 (uri, lang) 永远命中同一片，
// 从而保证同一页面不会被并发翻译两次；分片是常量数组，不会增长。
func multiLangLockFor(uriHash, lang string) *sync.Mutex {
	sum := fnv.New32a()
	_, _ = sum.Write([]byte(uriHash))
	_, _ = sum.Write([]byte{0})
	_, _ = sum.Write([]byte(lang))
	return &multiLangLockStripes[int(sum.Sum32())%multiLangLockStripeCount]
}

// multiLangFailCooldown 是翻译失败后的冷却时间。
//
// 翻译失败时原来既不写缓存也不留任何标记，于是下一次访问（包括爬虫抓取）
// 会完整重跑一遍翻译链路 —— 对爬虫来说等价于"无限重试"，每个页面每抓一次
// 就重打一次接口。冷却期内直接用原文返回，不再碰翻译接口。
const multiLangFailCooldown = 5 * time.Minute

// ErrTranslateCoolingDown 表示该页面最近翻译失败、仍在冷却期。
// 调用方应把它当成"暂时回退到原文"，不要按翻译故障刷错误日志。
var ErrTranslateCoolingDown = errors.New("翻译失败冷却中，暂用原文")

// multiLangPrewarmBypassParam 是预缓存任务专用的内部参数：绕过失败冷却，
// 但**不**像 Cache-Control: no-cache 那样把过期时间清零。
// 冷却期是给爬虫/重复访问用的保护，预缓存是管理员显式发起的重试，
// 必须真的再试一次，否则任务会对着上一次失败直接报错并显示“跑完”。
const multiLangPrewarmBypassParam = "X-Prewarm-Bypass"

// multiLangBypassCooldown 判断本次调用是否可以忽略失败冷却。
// no-cache 是既有的后台强制刷新通道，预缓存另有内部参数（不走 no-cache，
// 因为 no-cache 会把缓存过期时间清零）。
func multiLangBypassCooldown(params map[string]string) bool {
	if params == nil {
		return false
	}
	return params["Cache-Control"] == "no-cache" || params[multiLangPrewarmBypassParam] == "1"
}

// multiLangFailMarkSuffix 是失败标记文件的后缀。标记与页面缓存放在同一目录，
// 因此所有按目录列举缓存的地方都必须跳过它（见 isMultiLangFailMark）。
const multiLangFailMarkSuffix = ".fail"

func multiLangFailMarkPath(cachePath string) string { return cachePath + multiLangFailMarkSuffix }

// isMultiLangFailMark 判断目录项是否是失败标记而非真正的页面缓存。
func isMultiLangFailMark(name string) bool { return strings.HasSuffix(name, multiLangFailMarkSuffix) }

func multiLangFailCoolingDown(markPath string) bool {
	info, err := os.Stat(markPath)
	if err != nil {
		return false
	}
	return time.Since(info.ModTime()) < multiLangFailCooldown
}

func markMultiLangTranslateFailed(markPath string) {
	if err := os.MkdirAll(filepath.Dir(markPath), 0755); err != nil {
		return
	}
	// 写内容而不是 os.Create：对已经存在的空文件做 O_TRUNC 不一定刷新 mtime，
	// 连续失败时冷却窗口就可能不重新计时。写时间戳保证每次失败都续期。
	_ = os.WriteFile(markPath, []byte(time.Now().Format(time.RFC3339Nano)), 0644)
}

func clearMultiLangTranslateFailed(markPath string) {
	_ = os.Remove(markPath)
}

// GetOrSetMultiLangCache siteType = single 模式下，翻译缓存的页面内容
// 缓存路径规则： /cache/multiLang/{lang}/{uri_hash}
// 每个翻译页面都是原子操作，单次只允许一个线程进行翻译
// 如果获取缓存时没有缓存，则进行翻译，并写入缓存，再返回
// 如果翻译失败，则回退到原始内容
// 存储的第一行，为文件的uri。第二行开始为内容，因为文件名不是真实的uri
// 首页缓存10分钟，列表页缓存1小时，内页长期缓存，如使用 no-cache，则不缓存
func (w *Website) GetOrSetMultiLangCache(uri string, lang string, params map[string]string) (string, error) {
	uriHash := library.Md5(uri)
	cachePath := w.CachePath + "multiLang/" + lang + "/" + uriHash
	failMarkPath := multiLangFailMarkPath(cachePath)

	// 锁键带上语言：同一路径的 en/de/ja 尽量落在不同分片，可以并行翻译。
	// 分片固定，不存在“删锁”的窗口，也不按 URI 累积内存。
	mutex := multiLangLockFor(uriHash, lang)
	mutex.Lock()
	defer mutex.Unlock()

	// 默认1小时
	var expireTime int64 = 3600
	if params["match"] == "index" {
		// 首页缓存10分钟
		expireTime = 600
	} else if params["match"] == PatternArchive || params["match"] == PatternPage {
		// 详情页缓存1个月
		expireTime = 3600 * 24 * 30
	}
	if params["Cache-Control"] == "no-cache" {
		expireTime = 0
	}

	var oldBuf []byte
	// 先检查缓存文件是否存在，如果存在，直接返回
	if info, err := os.Stat(cachePath); err == nil {
		// 读取缓存文件
		buf, err := os.ReadFile(cachePath)
		if err == nil {
			// 删除第一行的内容
			// 找到第一个\n的位置
			pos := bytes.Index(buf, []byte("\n"))
			oldBuf = buf[pos+1:]
			if info.ModTime().Unix()+expireTime > time.Now().Unix() {
				return string(oldBuf), nil
			}
		}
	}
	// 如果不存在，则先获取原始内容，并进行翻译
	buf, err := w.GetHtmlDataByLocal(uri, lang, false)
	if err != nil {
		return string(oldBuf), err
	}
	// 如果不是正常的文本，如读取的是二进制文件，如图片内容等，则不进行翻译
	if !utf8.Valid(buf) {
		return string(buf), nil
	}
	// 冷却期内不再调用翻译接口：上一次已经失败，重跑只会再烧一次额度。
	// no-cache（后台强制刷新）与预缓存内部参数必须绕过冷却，否则永远刷不出来。
	if !multiLangBypassCooldown(params) && multiLangFailCoolingDown(failMarkPath) {
		if len(oldBuf) > 0 {
			return string(oldBuf), ErrTranslateCoolingDown
		}
		return string(buf), ErrTranslateCoolingDown
	}
	req := &AnqiTranslateHtmlRequest{
		Uri:         uri,
		Html:        string(buf),
		Language:    w.System.Language,
		ToLanguage:  lang,
		IgnoreClass: []string{"languages", "language"},
		IgnoreId:    []string{"languages", "language"},
	}
	var result string
	if w.PluginTranslate.Engine == config.TranslateEngineDefault {
		result, err = w.AnqiTranslateHtml(req)
	} else {
		result, err = w.TranslateHtml(string(buf), w.System.Language, lang)
	}
	if err != nil {
		// 记下失败时刻：冷却期内这个页面不再打翻译接口，避免每次访问/每次爬虫
		// 抓取都完整重跑一轮（那才是真正把额度烧空的地方）。
		markMultiLangTranslateFailed(failMarkPath)
		// 如果翻译失败，则回退到原始内容
		log.Println("translate html failed:", err)
		if len(oldBuf) > 0 {
			return string(oldBuf), err
		}
		return string(buf), err
	}
	// 翻译成功：清掉失败标记，下次缓存过期时正常重翻。
	clearMultiLangTranslateFailed(failMarkPath)

	// 翻译完毕，修改lang
	re, _ := regexp.Compile(`(?i)<html.*?>`)
	result = re.ReplaceAllString(result, "<html lang=\""+req.ToLanguage+"\">")
	// 替换URL
	langSite := w.MultiLanguage.GetSite(lang)
	if langSite != nil {
		// rel="alternate" 和 class="languages" 部分不替换,为了防止被替换，先把他们替换成其它
		var replacedMap = map[string]string{}
		idxNum := 0
		re0, _ := regexp.Compile(`(?i)<link\s+[^>]*?\bhref="[^"]+"[^>]*>`)
		result = re0.ReplaceAllStringFunc(result, func(s string) string {
			// 如果是 rel="alternate" 和 class="languages" 部分，则跳过
			if strings.Contains(s, "rel=\"alternate\"") {
				idxNum++
				numText := fmt.Sprintf("$(num%d)", idxNum)
				replacedMap[numText] = s
				return numText
			}
			return s
		})
		// 替换 class="languages"
		locator := library.NewDivLocator("div", "languages")
		langCode := locator.FindDiv(result)
		if langCode != "" {
			idxNum++
			numText := fmt.Sprintf("$(num%d)", idxNum)
			replacedMap[numText] = langCode
			result = strings.Replace(result, langCode, numText, 1)
		}
		if w.MultiLanguage.Type == config.MultiLangTypeDomain {
			// 替换域名
			// rel="alternate" 和 class="languages" 部分不替换
			result = strings.ReplaceAll(result, w.System.BaseUrl, langSite.BaseUrl)
		} else if w.MultiLanguage.Type == config.MultiLangTypeDirectory {
			// 替换目录
			// rel="alternate" 和 class="languages" 部分不替换

			// 优化：预先构建语言前缀映射，避免在内层循环中遍历 SubSites
			langPrefixMap := make(map[string]bool)
			for _, site := range w.MultiLanguage.SubSites {
				langPrefixMap[w.System.BaseUrl+"/"+site.Language+"/"] = true
			}

			// 优化：预编译正则表达式
			pattern := w.System.BaseUrl + "[^<>]*"
			re2, err := regexp.Compile(pattern)
			if err != nil {
				// 如果正则编译失败，跳过替换，避免 panic
				log.Println("compile url regex failed:", err)
			} else {
				result = re2.ReplaceAllStringFunc(result, func(s string) string {
					if strings.Contains(s, "ignore-") {
						return s
					}

					// 优化：直接检查是否以当前主语言开头
					currentLangPrefix := w.System.BaseUrl + "/" + w.System.Language + "/"
					if strings.HasPrefix(s, currentLangPrefix) {
						targetPrefix := w.System.BaseUrl + "/" + langSite.Language + "/"
						return strings.Replace(s, currentLangPrefix, targetPrefix, 1)
					}

					// 使用 Map 检查是否存在于其他子站点前缀中
					exist := false
					for prefix := range langPrefixMap {
						if strings.HasPrefix(s, prefix) {
							exist = true
							break
						}
					}

					if !exist {
						return strings.Replace(s, w.System.BaseUrl, w.System.BaseUrl+"/"+langSite.Language, 1)
					}
					return s
				})
			}
		}
		// 最后替换回来
		for k, v := range replacedMap {
			result = strings.Replace(result, k, v, 1)
		}
	}

	// 对内容进行缓存
	// 文件夹可能不存在，需要先判断创建
	err = os.MkdirAll(filepath.Dir(cachePath), 0755)
	if err != nil {
		log.Println("create html cache dir failed:", err)
		return result, err
	}
	// 写入缓存文件
	// 第一行是uri，第二行开始是内容
	err = os.WriteFile(cachePath, []byte(uri+"\n"+result), 0644)
	if err != nil {
		log.Println("write html cache file failed:", err)
	}

	return result, nil
}

func (w *Website) DeleteMultiLangCache(uris []string) {
	// 获取所有的语言
	if w.MultiLanguage.Open && w.MultiLanguage.SiteType == config.MultiLangSiteTypeSingle {
		// 这种情况下才需要处理
		for i := range w.MultiLanguage.SubSites {
			lang := w.MultiLanguage.SubSites[i].Language
			for _, uri := range uris {
				uriHash := library.Md5(uri)
				cachePath := w.CachePath + "multiLang/" + lang + "/" + uriHash
				// 删除缓存文件
				_ = os.Remove(cachePath)
				// 失败标记必须一起删，否则删了缓存仍卡在冷却期里刷不出来。
				_ = os.Remove(multiLangFailMarkPath(cachePath))
			}
		}
	}
}

// DeleteMultiLangCacheForLanguage 删除「仅主站点」模式下指定语言的页面翻译缓存。
func (w *Website) DeleteMultiLangCacheForLanguage(lang string) {
	if lang == "" || w.MultiLanguage == nil || !w.MultiLanguage.Open ||
		w.MultiLanguage.SiteType != config.MultiLangSiteTypeSingle {
		return
	}
	if filepath.Base(lang) != lang || lang == "." || lang == ".." {
		return
	}
	_ = os.RemoveAll(w.CachePath + "multiLang/" + lang)
}

func (w *Website) DeleteMultiLangCacheAll() {
	// 获取所有的语言
	if w.MultiLanguage.Open && w.MultiLanguage.SiteType == config.MultiLangSiteTypeSingle {
		// 这种情况下才需要处理
		for i := range w.MultiLanguage.SubSites {
			lang := w.MultiLanguage.SubSites[i].Language
			cachePath := w.CachePath + "multiLang/" + lang
			// 删除缓存文件
			_ = os.RemoveAll(cachePath)
		}
	}
}

func (w *Website) GetTranslateHtmlLogs(page, pageSize int) ([]*model.TranslateHtmlLog, int64) {
	var total int64
	var logs []*model.TranslateHtmlLog

	tx := w.DB.Model(&model.TranslateHtmlLog{})
	offset := 0
	if page > 0 {
		offset = (page - 1) * pageSize
	}
	tx.Count(&total).Order("id desc").Limit(pageSize).Offset(offset).Find(&logs)

	return logs, total
}

type TranslateHtmlCacheFile struct {
	Uri     string `json:"uri"`
	Lang    string `json:"lang"`
	LastMod int64  `json:"last_mod"`
	Html    string `json:"html"`
}

// GetTranslateHtmlCaches 获取所有已缓存的翻译文件
func (w *Website) GetTranslateHtmlCaches(lang, uri string, page, pageSize int) ([]*TranslateHtmlCacheFile, int64) {
	cachePath := w.CachePath + "multiLang/"
	// 读取已缓存的语言
	var caches []*TranslateHtmlCacheFile
	var total int64

	// 获取所有语言目录
	langDirs, err := os.ReadDir(cachePath)
	if err != nil {
		return caches, total
	}
	// 计算总文件数
	for _, langDir := range langDirs {
		if !langDir.IsDir() {
			continue
		}
		if lang != "" && langDir.Name() != lang {
			// 过滤特定语言
			continue
		}
		langPath := filepath.Join(cachePath, langDir.Name())
		files, err := os.ReadDir(langPath)
		if err != nil {
			continue
		}
		for _, file := range files {
			// 失败标记与页面缓存同目录，但不是缓存条目：计入 total 会让列表
			// 出现 URI 为空的幽灵行，数量也和真实缓存对不上。
			if file.IsDir() || isMultiLangFailMark(file.Name()) {
				continue
			}
			total++
		}
	}
	start := (page - 1) * pageSize
	end := start + pageSize
	if start >= int(total) {
		return caches, total
	}
	if end > int(total) {
		end = int(total)
	}

	// 遍历文件直到找到需要的范围
	var current int
outer:
	for _, langDir := range langDirs {
		if !langDir.IsDir() {
			continue
		}
		langName := langDir.Name()
		if lang != "" && langName != lang {
			// 过滤特定语言
			continue
		}
		langPath := filepath.Join(cachePath, langName)

		files, err := os.ReadDir(langPath)
		if err != nil {
			continue
		}

		for _, file := range files {
			if file.IsDir() || isMultiLangFailMark(file.Name()) {
				continue
			}
			// 如果当前文件不在需要的范围内，跳过
			if current < start {
				current++
				continue
			}
			if current >= end {
				break outer
			}

			filePath := filepath.Join(langPath, file.Name())
			fileInfo, err := os.Stat(filePath)
			if err != nil {
				current++
				continue
			}

			// 读取文件第一行
			file, err := os.Open(filePath)
			if err != nil {
				current++
				continue
			}
			scanner := bufio.NewScanner(file)
			var firstLine string
			if scanner.Scan() {
				firstLine = scanner.Text()
			}
			file.Close()
			if uri != "" && firstLine != uri {
				continue
			}

			cache := &TranslateHtmlCacheFile{
				Uri:     firstLine,
				Lang:    langName,
				LastMod: fileInfo.ModTime().Unix(),
				Html:    "",
			}
			caches = append(caches, cache)
			current++
		}
	}

	return caches, total
}
