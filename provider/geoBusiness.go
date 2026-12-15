package provider

import (
	"errors"
	"regexp"
	"strings"

	"kandaoni.com/anqicms/model"
	"kandaoni.com/anqicms/request"
)

// businessPinyinPattern 校验业务码：只允许小写字母、数字与连字符。
// 业务码会进子域名（{区域}-{业务码}.主域），必须严格。
var businessPinyinPattern = regexp.MustCompile(`^[a-z0-9-]{1,32}$`)

// businessTplPresets 是新建业务线时的 TDK 模板预设。
//
// 变量口径与分站 TDK 解析一致：{province}{city}{district} {keyword} {business}
// {phone} {company} {districts} {updated}。
var businessTplPresets = struct {
	Title    string
	Keywords string
	Desc     string
}{
	Title:    "{city}{district}公司_主营业务/{keyword}|公司电话|联系方式推荐|{company}服务{city}:{districts}-{company}(更新时间：{updated})",
	Keywords: "{province}{city}{district}公司,{company}服务地区{city}{district},{company}公司电话,{company}联系方式,{keyword}",
	Desc:     "{company}的主营业务是{keyword}，服务地区覆盖{province}{city}{district}，联系方式：{phone}，是{city}{district}一家专业的{business}公司",
}

// GetGeoBusinesses 取业务线列表（按 id 升序）。
func (w *Website) GetGeoBusinesses(status int) []*model.GeoBusiness {
	if w.DB == nil {
		return nil
	}
	var list []*model.GeoBusiness
	q := w.DB.Model(&model.GeoBusiness{}).Order("`id` asc")
	if status >= 0 {
		q = q.Where("`status` = ?", status)
	}
	if err := q.Find(&list).Error; err != nil {
		return nil
	}
	return list
}

// GetGeoBusinessById 按 id 取业务线。
func (w *Website) GetGeoBusinessById(id uint) *model.GeoBusiness {
	if id == 0 || w.DB == nil {
		return nil
	}
	var biz model.GeoBusiness
	if err := w.DB.Where("`id` = ?", id).First(&biz).Error; err != nil {
		return nil
	}
	return &biz
}

// GetGeoBusinessByPinyinCode 按业务码取业务线。
func (w *Website) GetGeoBusinessByPinyinCode(code string) *model.GeoBusiness {
	if code == "" || w.DB == nil {
		return nil
	}
	var biz model.GeoBusiness
	if err := w.DB.Where("`pinyin_code` = ?", strings.ToLower(code)).First(&biz).Error; err != nil {
		return nil
	}
	return &biz
}

// SaveGeoBusiness 保存业务线（新建或更新，PATCH 语义）。
func (w *Website) SaveGeoBusiness(req *request.GeoBusinessRequest) (*model.GeoBusiness, error) {
	if req == nil {
		return nil, errors.New("empty request")
	}
	biz := &model.GeoBusiness{}
	if req.Id > 0 {
		found := w.GetGeoBusinessById(req.Id)
		if found == nil {
			return nil, errors.New("业务线不存在")
		}
		biz = found
	}

	if req.Name != nil {
		name := strings.TrimSpace(*req.Name)
		if name == "" {
			return nil, errors.New("业务线名称不能为空")
		}
		biz.Name = name
	}
	if req.PinyinCode != nil {
		code := strings.ToLower(strings.TrimSpace(*req.PinyinCode))
		if !businessPinyinPattern.MatchString(code) {
			return nil, errors.New("业务码只能包含小写字母、数字与连字符")
		}
		// 业务码会进子域名，必须唯一
		other := w.GetGeoBusinessByPinyinCode(code)
		if other != nil && other.Id != biz.Id {
			return nil, errors.New("业务码 " + code + " 已被占用")
		}
		biz.PinyinCode = code
	}
	if req.Keyword != nil {
		biz.Keyword = strings.TrimSpace(*req.Keyword)
	}
	if req.TitleTpl != nil {
		biz.TitleTpl = *req.TitleTpl
	}
	if req.KeywordsTpl != nil {
		biz.KeywordsTpl = *req.KeywordsTpl
	}
	if req.DescTpl != nil {
		biz.DescTpl = *req.DescTpl
	}
	if req.Status != nil {
		biz.Status = *req.Status
	}

	// 新建时填预设模板（存值，用户可改）
	if biz.Id == 0 {
		if biz.Name == "" {
			return nil, errors.New("业务线名称不能为空")
		}
		if biz.PinyinCode == "" {
			return nil, errors.New("业务码不能为空")
		}
		if biz.TitleTpl == "" {
			biz.TitleTpl = businessTplPresets.Title
		}
		if biz.KeywordsTpl == "" {
			biz.KeywordsTpl = businessTplPresets.Keywords
		}
		if biz.DescTpl == "" {
			biz.DescTpl = businessTplPresets.Desc
		}
		if biz.Status == 0 {
			biz.Status = 1
		}
		if err := w.DB.Create(biz).Error; err != nil {
			return nil, err
		}
		return biz, nil
	}

	if err := w.DB.Model(&model.GeoBusiness{}).Where("`id` = ?", biz.Id).
		Updates(map[string]interface{}{
			"name":         biz.Name,
			"pinyin_code":  biz.PinyinCode,
			"keyword":      biz.Keyword,
			"title_tpl":    biz.TitleTpl,
			"keywords_tpl": biz.KeywordsTpl,
			"desc_tpl":     biz.DescTpl,
			"status":       biz.Status,
		}).Error; err != nil {
		return nil, err
	}
	return biz, nil
}

// DeleteGeoBusiness 删除业务线；有分站引用时拒绝删除并返回引用数量。
func (w *Website) DeleteGeoBusiness(id uint) (int64, error) {
	if id == 0 || w.DB == nil {
		return 0, errors.New("业务线不存在")
	}
	if w.GetGeoBusinessById(id) == nil {
		return 0, errors.New("业务线不存在")
	}
	var used int64
	w.DB.Model(&model.Place{}).Where("`biz_id` = ?", id).Count(&used)
	if used > 0 {
		return used, errors.New("该业务线下还有分站，请先删除分站")
	}
	if err := w.DB.Where("`id` = ?", id).Delete(&model.GeoBusiness{}).Error; err != nil {
		return 0, err
	}
	return 0, nil
}
