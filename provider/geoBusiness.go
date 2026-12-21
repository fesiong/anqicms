package provider

import (
	"errors"
	"kandaoni.com/anqicms/library/dialect"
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
//
// 默认文案按规格 R-411 的表取值（存值，用户可改：这里存的是**当时**的默认，
// 用户改过就不该被后续版本覆盖）。
var businessTplPresets = struct {
	Title    string
	Keywords string
	Desc     string
}{
	Title:    "{district}{keyword}_{city}{keyword}厂家_{siteName}",
	Keywords: "{district}{keyword},{city}{keyword},{keyword}厂家,{keyword}价格",
	Desc:     "{city}{district}{keyword}厂家直供，主营{business}，联系电话{phone}，服务{region}及周边地区。",
}

// GetGeoBusinesses 取业务线列表（按 id 升序）。
func (w *Website) GetGeoBusinesses(status int) []*model.GeoBusiness {
	if w.DB == nil {
		return nil
	}
	var list []*model.GeoBusiness
	q := w.DB.Model(&model.GeoBusiness{}).Order(dialect.Q(w.DB, "`id` asc"))
	if status >= 0 {
		q = q.Where(dialect.Q(q, "`status` = ?"), status)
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
	if err := w.DB.Where(dialect.Q(w.DB, "`id` = ?"), id).First(&biz).Error; err != nil {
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
	if err := w.DB.Where(dialect.Q(w.DB, "`pinyin_code` = ?"), strings.ToLower(code)).First(&biz).Error; err != nil {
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
		// 新建默认启用；但显式传 status=0（停用）必须落库，不能被默认值覆盖。
		if req.Status == nil {
			biz.Status = 1
		}
		if err := w.DB.Create(biz).Error; err != nil {
			return nil, err
		}
		// status 列带 default:1，GORM 的 Create 会把零值字段交给数据库默认值填成 1；
		// 显式传 0（停用）时补一次更新，把真正的 0 落库。
		if req.Status != nil && *req.Status == 0 {
			if err := w.DB.Model(&model.GeoBusiness{}).Where(dialect.Q(w.DB, "`id` = ?"), biz.Id).
				UpdateColumn("status", 0).Error; err != nil {
				return nil, err
			}
			biz.Status = 0
		}
		return biz, nil
	}

	if err := w.DB.Model(&model.GeoBusiness{}).Where(dialect.Q(w.DB, "`id` = ?"), biz.Id).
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
	w.DB.Model(&model.Place{}).Where(dialect.Q(w.DB, "`biz_id` = ?"), id).Count(&used)
	if used > 0 {
		return used, errors.New("该业务线下还有分站，请先删除分站")
	}
	if err := w.DB.Where(dialect.Q(w.DB, "`id` = ?"), id).Delete(&model.GeoBusiness{}).Error; err != nil {
		return 0, err
	}
	return 0, nil
}
