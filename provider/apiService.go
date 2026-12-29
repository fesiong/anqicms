package provider

import (
	"encoding/json"
	"errors"
	"fmt"
	"kandaoni.com/anqicms/library/dialect"
	"math"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"

	"gorm.io/gorm"
	"kandaoni.com/anqicms/config"
	"kandaoni.com/anqicms/library"
	"kandaoni.com/anqicms/model"
	"kandaoni.com/anqicms/provider/fulltext"
	"kandaoni.com/anqicms/request"
	"kandaoni.com/anqicms/response"

	"github.com/lib/pq"
)

type SkuResponse struct {
	Id             int64                  `json:"id"`
	Title          string                 `json:"title"`
	Thumb          string                 `json:"thumb"`
	Currency       string                 `json:"currency"`
	CurrencySymbol string                 `json:"currency_symbol"`
	Price          int64                  `json:"price"`
	MinPrice       int64                  `json:"min_price"` //默认的最低价等于本价格
	MaxPrice       int64                  `json:"max_price"`
	HasSku         bool                   `json:"has_sku"`         // 是否有sku
	UserLimit      int                    `json:"user_limit"`      // 限购
	QuotaUsed      int                    `json:"quota_used"`      // 用户曾经购买过多少个该商品，用户限购
	OrderCount     int                    `json:"order_count"`     // 销量
	Stock          int64                  `json:"stock"`           // 库存
	OptionType     int                    `json:"option_type"`     // 规格类型
	Options        []*model.ArchiveOption `json:"options"`         // 规格选项
	Skus           []*model.ArchiveSku    `json:"skus"`            // 库存
	WholesaleRules []*model.WholesaleRule `json:"wholesale_rules"` // 批发规则
	Activity       *model.Activity        `json:"activity"`        // 营销活动
}

func (w *Website) ApiGetArchive(req *request.ApiArchiveRequest) (*model.Archive, error) {
	var archive *model.Archive
	var err error
	if req.Id > 0 {
		archive = w.GetArchiveByIdFromCache(req.Id)
	}
	if req.UrlToken != "" {
		// 处理特殊的 prev and next
		if req.UrlToken == "prev" || req.UrlToken == "next" {
			if archive == nil {
				return nil, errors.New("no archive found")
			}
			if req.UrlToken == "prev" {
				archive, err = w.GetPreviousArchive(int64(archive.CategoryId), archive.Id)
				if err != nil {
					return nil, err
				}
			} else {
				archive, err = w.GetNextArchive(int64(archive.CategoryId), archive.Id)
				if err != nil {
					return nil, err
				}
			}
		} else {
			archive, err = w.GetArchiveByUrlToken(req.UrlToken)
			// 处理sku的情况
			if err != nil {
				archiveSku, err := w.GetArchiveSkuByUrlToken(req.UrlToken)
				if err != nil {
					return nil, err
				}
				archive, err = w.GetArchiveById(archiveSku.ArchiveId)
				if err != nil {
					return nil, err
				}

				archiveSku.Thumb = archiveSku.GetThumb(w.PluginStorage.StorageUrl, w.Content.DefaultThumb)
				archiveSku.Link = w.GetUrl("archive", archive, 0, archiveSku)
				options, _ := w.GetArchiveOptions(archive.Id)
				archiveSku.Values = archiveSku.BuildValues(options)
				archive.Sku = archiveSku
			}
		}
	}
	if archive == nil {
		return nil, errors.New("no archive found")
	}
	if req.Variant > 0 {
		archiveSku, err := w.GetArchiveSkuById(archive.Id, req.Variant)
		if err == nil {
			archiveSku.Thumb = archiveSku.GetThumb(w.PluginStorage.StorageUrl, w.Content.DefaultThumb)
			archiveSku.Link = w.GetUrl("archive", archive, 0, archiveSku)
			options, _ := w.GetArchiveOptions(archive.Id)
			archiveSku.Values = archiveSku.BuildValues(options)
			archive.Sku = archiveSku
		}
	}

	if err != nil && req.Id > 0 {
		if req.UserId > 0 {
			archiveDraft, err2 := w.GetArchiveDraftById(req.Id)
			if err2 == nil {
				if archiveDraft.UserId != req.UserId {
					return nil, errors.New("no archive found")
				} else {
					archive = &archiveDraft.Archive
					err = nil
				}
			}
		}
	}
	if err != nil {
		return nil, err
	}
	// if read level larger than 0, then need to check permission
	if req.UserId > 0 {
		archive = w.CheckArchiveHasOrder(req.UserId, archive, req.UserGroup)
		if archive.Price > 0 {
			discount, _ := w.GetUserDiscount(req.UserId, req.UserInfo)
			if discount > 0 {
				archive.FavorablePrice = archive.Price * discount / 100
			}
		}
	}

	// if read level larger than 0, then need to check permission
	if archive.ReadLevel > 0 && !archive.HasOrdered {
		archive.ArchiveData = &model.ArchiveData{
			Content: w.TplTr("ThisContentRequiresUserLevel%dOrAboveToRead", archive.ReadLevel),
		}
	} else {
		// 读取data
		archive.ArchiveData, _ = w.GetArchiveDataById(archive.Id)
	}
	if req.UserId > 0 {
		exist := w.CheckFavorites(int64(req.UserId), []int64{archive.Id})
		if len(exist) > 0 {
			archive.IsFavorite = true
		}
	}
	// wholesaleRules
	if archive.ProductType == config.ProductTypeWholesale {
		archive.WholesaleRules, _ = w.GetArchiveWholesaleRules(archive.Id)
	}
	if archive.OptionType > 0 {
		skuInfo, _ := w.ApiGetSku(&request.ApiArchiveRequest{Id: archive.Id, UserId: req.UserId})
		archive.Options = skuInfo.Options
		if archive.OptionType == config.OptionTypeCombine {
			archive.Skus = skuInfo.Skus
		}
	}
	// 读取flag
	archive.Flag = w.GetArchiveFlags(archive.Id)
	// 读取分类
	archive.Category = w.GetCategoryFromCache(archive.CategoryId)
	if archive.Category != nil {
		archive.Category.Link = w.GetUrl("category", archive.Category, 0)
	}
	frontUrl := w.System.BaseUrl
	if w.System.FrontUrl != "" {
		frontUrl = w.System.FrontUrl
	}
	// 读取 extraDate
	archiveParams := w.GetArchiveExtra(archive.ModuleId, archive.Id, true)
	archive.Extra = make(map[string]config.CustomField, len(archiveParams))
	if len(archiveParams) > 0 {
		for i := range archiveParams {
			param := *archiveParams[i]
			if (param.Value == nil || param.Value == "" || param.Value == 0) &&
				param.Type != config.CustomFieldTypeRadio &&
				param.Type != config.CustomFieldTypeCheckbox &&
				param.Type != config.CustomFieldTypeSelect {
				param.Value = param.Default
			}
			if param.FollowLevel && !archive.HasOrdered {
				continue
			}
			if param.Type == config.CustomFieldTypeEditor && req.Render {
				param.Value = library.MarkdownToHTML(fmt.Sprint(param.Value), frontUrl, w.Content.FilterOutlink)
			} else if param.Type == config.CustomFieldTypeArchive {
				// 列表
				arcIds, ok := param.Value.([]int64)
				if !ok && param.Default != "" {
					value, _ := strconv.ParseInt(fmt.Sprint(param.Default), 10, 64)
					if value > 0 {
						arcIds = append(arcIds, value)
					}
				}
				if len(arcIds) > 0 {
					archives, _, _ := w.GetArchiveList(func(tx *gorm.DB) *gorm.DB {
						return tx.Where(dialect.Q(tx, "archives.`id` IN (?)"), arcIds)
					}, "archives.id ASC", 0, len(arcIds))
					param.Value = archives
				} else {
					param.Value = nil
				}
			} else if param.Type == config.CustomFieldTypeCategory {
				value, ok := param.Value.(int64)
				if !ok && param.Default != "" {
					value, _ = strconv.ParseInt(fmt.Sprint(param.Default), 10, 64)
				}
				if value > 0 {
					// 共享缓存里的指针不能就地改：拷贝一份再补 Link
					// （GetCacheCategoriesByIds 里也是这么做的，见那里的注释）
					category := CloneCategory(w.GetCategoryFromCache(uint(value)))
					if category != nil {
						if category.Link == "" {
							category.Link = w.GetUrl("category", category, 0)
						}
						param.Value = category
					} else {
						param.Value = nil
					}
				} else {
					param.Value = nil
				}
			}
			archive.Extra[i] = param
		}
	}
	tags := w.GetTagsByItemId(archive.Id)
	archive.Tags = tags
	if len(archive.Password) > 0 {
		// password is not visible for user
		password := req.Password
		if password == archive.Password {
			archive.PasswordValid = true
		}
		archive.Password = ""
		archive.HasPassword = true
		// 带密码的文档，如果密码不正确，则不显示内容
		if archive.PasswordValid == false {
			archive.ArchiveData = nil
		}
	}
	if archive.ArchiveData != nil {
		// convert markdown to html
		if req.Render {
			archive.ArchiveData.Content = library.MarkdownToHTML(archive.ArchiveData.Content, frontUrl, w.Content.FilterOutlink)
		}
		re, _ := regexp.Compile(`(?i)<img.*?src="(.+?)".*?>`)
		archive.ArchiveData.Content = re.ReplaceAllStringFunc(archive.ArchiveData.Content, func(s string) string {
			match := re.FindStringSubmatch(s)
			if len(match) < 2 {
				return s
			}
			if !strings.HasPrefix(match[1], "http") {
				res := frontUrl + match[1]
				s = strings.Replace(s, match[1], res, 1)
			}
			return s
		})
		archive.Content = archive.ArchiveData.Content
	}

	return archive, nil
}

func (w *Website) ApiGetArchives(req *request.ApiArchiveListRequest) ([]*model.Archive, int64) {
	var module *model.Module
	// var categoryDetail *model.Category
	// if len(req.CategoryIds) > 0 {
	// 	categoryDetail = w.GetCategoryFromCache(uint(req.CategoryIds[0]))
	// 	if categoryDetail != nil && req.ModuleId == 0 {
	// 		req.ModuleId = int64(categoryDetail.ModuleId)
	// 	}
	// }
	module = w.GetModuleFromCache(uint(req.ModuleId))
	if req.TagId > 0 {
		req.TagIds = append(req.TagIds, req.TagId)
	}
	var tmpResult = make([]*model.Archive, 0, req.Limit)
	var archives []*model.Archive
	var total int64
	if req.Type == "related" {
		//获取id
		var categoryId = uint(0)
		var keywords string
		if len(req.CategoryIds) > 0 {
			categoryId = uint(req.CategoryIds[0])
		}
		if req.Like != "relation" && req.Id > 0 {
			archive := w.GetArchiveByIdFromCache(req.Id)
			if archive != nil {
				categoryId = archive.CategoryId
				keywords = strings.Split(strings.ReplaceAll(archive.Keywords, "，", ","), ",")[0]
				category := w.GetCategoryFromCache(categoryId)
				if category != nil {
					req.ModuleId = int64(category.ModuleId)
				}
			}
		}
		// 允许通过keywords调用
		if len(req.Keywords) > 0 {
			keywords = req.Keywords
		}

		if req.Like == "keywords" {
			archives = w.getRelatedKeywordArchives(req, categoryId, keywords)
		} else if req.Like == "relation" {
			if categoryId > 0 || req.ModuleId > 0 || len(req.ExcludeCategoryIds) > 0 {
				archives, total, _ = w.GetArchiveList(func(tx *gorm.DB) *gorm.DB {
					tx = tx.Table(dialect.Q(tx, "`archives` as archives")).Group("archives.id").
						Joins(dialect.Q(tx, "INNER JOIN `archive_relations` as t ON archives.id = t.relation_id AND t.archive_id = ? AND archives.`id` != ?"), req.Id, req.Id)
					if w.Content.MultiCategory == 1 && (categoryId > 0 || len(req.ExcludeCategoryIds) > 0) {
						tx = tx.Joins("INNER JOIN archive_categories ON archives.id = archive_categories.archive_id")
					}
					if categoryId > 0 {
						if w.Content.MultiCategory == 1 {
							tx = tx.Where("archive_categories.category_id = ?", categoryId)
						} else {
							tx = tx.Where(dialect.Q(tx, "archives.`category_id` = ?"), categoryId)
						}
					}
					if req.ModuleId > 0 {
						tx = tx.Where(dialect.Q(tx, "archives.`module_id` = ?"), req.ModuleId)
					}
					if len(req.ExcludeCategoryIds) > 0 {
						if w.Content.MultiCategory == 1 {
							tx = tx.Where("archive_categories.category_id NOT IN (?)", req.ExcludeCategoryIds)
						} else {
							tx = tx.Where(dialect.Q(tx, "archives.`category_id` NOT IN (?)"), req.ExcludeCategoryIds)
						}
					}

					return tx
				}, "archives.id DESC", 0, req.Limit, req.Offset)
			} else {
				archives = w.GetArchiveRelations(req.Id)
			}
		} else if req.Like == "tag" {
			// 根据tag来调用相关
			var tmpTagIds []uint
			w.DB.WithContext(w.Ctx()).Model(&model.TagData{}).Where(dialect.Q(w.DB, "`item_id` = ?"), req.Id).Pluck("tag_id", &tmpTagIds)
			if len(tmpTagIds) > 0 {
				archives, total, _ = w.GetArchiveList(func(tx *gorm.DB) *gorm.DB {
					tx = tx.Table(dialect.Q(tx, "`archives` as archives")).Group("archives.id").
						Joins(dialect.Q(tx, "INNER JOIN `tag_data` as t ON archives.id = t.item_id AND t.`tag_id` IN (?) AND archives.`id` != ?"), tmpTagIds, req.Id)
					if w.Content.MultiCategory == 1 && (categoryId > 0 || len(req.ExcludeCategoryIds) > 0) {
						tx = tx.Joins("INNER JOIN archive_categories ON archives.id = archive_categories.archive_id")
					}
					if categoryId > 0 {
						if w.Content.MultiCategory == 1 {
							tx = tx.Where("archive_categories.category_id = ?", categoryId)
						} else {
							tx = tx.Where(dialect.Q(tx, "archives.`category_id` = ?"), categoryId)
						}
					}
					if req.ModuleId > 0 {
						tx = tx.Where(dialect.Q(tx, "archives.`module_id` = ?"), req.ModuleId)
					}
					if len(req.ExcludeCategoryIds) > 0 {
						if w.Content.MultiCategory == 1 {
							tx = tx.Where("archive_categories.category_id NOT IN (?)", req.ExcludeCategoryIds)
						} else {
							tx = tx.Where(dialect.Q(tx, "archives.`category_id` NOT IN (?)"), req.ExcludeCategoryIds)
						}
					}

					return tx
				}, "archives.id DESC", 0, req.Limit, req.Offset)
			}
		} else if req.Like == "id" {
			halfLimit := int(math.Ceil(float64(req.Limit) / 2))
			archives1, _, _ := w.GetArchiveList(func(tx *gorm.DB) *gorm.DB {
				if w.Content.MultiCategory == 1 {
					// 多分类支持
					tx = tx.Joins("INNER JOIN archive_categories ON archives.id = archive_categories.archive_id and archive_categories.category_id = ?", categoryId)
				} else {
					tx = tx.Where(dialect.Q(tx, "`category_id` = ?"), categoryId)
				}
				if req.ModuleId > 0 {
					tx = tx.Where(dialect.Q(tx, "archives.`module_id` = ?"), req.ModuleId)
				}
				if len(req.ExcludeCategoryIds) > 0 {
					if w.Content.MultiCategory == 1 {
						tx = tx.Where("archive_categories.category_id NOT IN (?)", req.ExcludeCategoryIds)
					} else {
						tx = tx.Where(dialect.Q(tx, "`category_id` NOT IN (?)"), req.ExcludeCategoryIds)
					}
				}
				tx = tx.Where(dialect.Q(tx, "archives.`id` > ?"), req.Id)
				return tx
			}, "archives.id ASC", 0, req.Limit, req.Offset)
			archives2, _, _ := w.GetArchiveList(func(tx *gorm.DB) *gorm.DB {
				if w.Content.MultiCategory == 1 {
					// 多分类支持
					tx = tx.Joins("INNER JOIN archive_categories ON archives.id = archive_categories.archive_id and archive_categories.category_id = ?", categoryId)
				} else {
					tx = tx.Where(dialect.Q(tx, "`category_id` = ?"), categoryId)
				}
				if req.ModuleId > 0 {
					tx = tx.Where(dialect.Q(tx, "archives.`module_id` = ?"), req.ModuleId)
				}
				if len(req.ExcludeCategoryIds) > 0 {
					if w.Content.MultiCategory == 1 {
						tx = tx.Where("archive_categories.category_id NOT IN (?)", req.ExcludeCategoryIds)
					} else {
						tx = tx.Where(dialect.Q(tx, "`category_id` NOT IN (?)"), req.ExcludeCategoryIds)
					}
				}
				tx = tx.Where(dialect.Q(tx, "archives.`id` < ?"), req.Id)
				return tx
			}, "archives.id DESC", 0, req.Limit, req.Offset)
			if len(archives1)+len(archives2) > req.Limit {
				if len(archives1) > halfLimit && len(archives2) > halfLimit {
					archives1 = archives1[:halfLimit]
					archives2 = archives2[:halfLimit]
				} else if len(archives1) > len(archives2) {
					archives1 = archives1[:req.Limit-len(archives2)]
				} else if len(archives2) > len(archives1) {
					archives2 = archives2[:req.Limit-len(archives1)]
				}
			}
			archives = append(archives2, archives1...)
			// 如果数量超过，则截取
			if len(archives) > req.Limit {
				archives = archives[:req.Limit]
			}
		} else {
			// 检查是否有相关文档
			archives = w.GetArchiveRelations(req.Id)
			if len(archives) == 0 {
				halfLimit := int(math.Ceil(float64(req.Limit) / 2))
				archives1, _, _ := w.GetArchiveList(func(tx *gorm.DB) *gorm.DB {
					if w.Content.MultiCategory == 1 {
						// 多分类支持
						tx = tx.Group("archives.id").Joins("INNER JOIN archive_categories ON archives.id = archive_categories.archive_id and archive_categories.category_id = ?", categoryId)
					} else {
						tx = tx.Where(dialect.Q(tx, "`category_id` = ?"), categoryId)
					}
					if req.ModuleId > 0 {
						tx = tx.Where(dialect.Q(tx, "archives.`module_id` = ?"), req.ModuleId)
					}
					if len(req.ExcludeCategoryIds) > 0 {
						if w.Content.MultiCategory == 1 {
							tx = tx.Group("archives.id").Where("archive_categories.category_id NOT IN (?)", req.ExcludeCategoryIds)
						} else {
							tx = tx.Where(dialect.Q(tx, "`category_id` NOT IN (?)"), req.ExcludeCategoryIds)
						}
					}
					tx = tx.Where(dialect.Q(tx, "archives.`id` > ?"), req.Id)
					return tx
				}, "archives.id ASC", 0, req.Limit, req.Offset)
				archives2, _, _ := w.GetArchiveList(func(tx *gorm.DB) *gorm.DB {
					if w.Content.MultiCategory == 1 {
						// 多分类支持
						tx = tx.Group("archives.id").Joins("INNER JOIN archive_categories ON archives.id = archive_categories.archive_id and archive_categories.category_id = ?", categoryId)
					} else {
						tx = tx.Where(dialect.Q(tx, "`category_id` = ?"), categoryId)
					}
					if req.ModuleId > 0 {
						tx = tx.Where(dialect.Q(tx, "archives.`module_id` = ?"), req.ModuleId)
					}
					if len(req.ExcludeCategoryIds) > 0 {
						if w.Content.MultiCategory == 1 {
							tx = tx.Group("archives.id").Where("archive_categories.category_id NOT IN (?)", req.ExcludeCategoryIds)
						} else {
							tx = tx.Where(dialect.Q(tx, "`category_id` NOT IN (?)"), req.ExcludeCategoryIds)
						}
					}
					tx = tx.Where(dialect.Q(tx, "archives.`id` < ?"), req.Id)
					return tx
				}, "archives.id DESC", 0, req.Limit, req.Offset)
				if len(archives1)+len(archives2) > req.Limit {
					if len(archives1) > halfLimit && len(archives2) > halfLimit {
						archives1 = archives1[:halfLimit]
						archives2 = archives2[:halfLimit]
					} else if len(archives1) > len(archives2) {
						archives1 = archives1[:req.Limit-len(archives2)]
					} else if len(archives2) > len(archives1) {
						archives2 = archives2[:req.Limit-len(archives1)]
					}
				}
				archives = append(archives2, archives1...)
				// 如果数量超过，则截取
				if len(archives) > req.Limit {
					archives = archives[:req.Limit]
				}
			}
		}
	} else {
		var fulltextSearch bool
		var fulltextTotal int64
		var err2 error
		var ids []int64
		var searchCatIds []uint
		var searchTagIds []uint
		if len(req.Q) > 0 {
			var tmpDocs []fulltext.TinyArchive
			tmpDocs, fulltextTotal, err2 = w.Search(req.Q, uint(req.ModuleId), req.Page, req.Limit)
			if err2 == nil {
				fulltextSearch = true
				for _, doc := range tmpDocs {
					if doc.Type == fulltext.ArchiveType {
						ids = append(ids, doc.Id)
					} else if doc.Type == fulltext.CategoryType {
						searchCatIds = append(searchCatIds, uint(doc.Id))
					} else if doc.Type == fulltext.TagType {
						searchTagIds = append(searchTagIds, uint(doc.Id))
					} else {
						// 其他值
					}
				}
				if len(tmpDocs) == 0 || len(ids) == 0 {
					ids = append(ids, 0)
				}
				req.Offset = 0
			}
		}
		if len(searchCatIds) > 0 {
			cats := w.GetCacheCategoriesByIds(searchCatIds)
			// 将cats 按 searchCatIds 顺序排列
			idToIndex := make(map[uint]int)
			// 建立ID到索引的映射关系
			for i, id := range searchCatIds {
				idToIndex[id] = i
			}

			// 按照映射的索引进行排序
			sort.Slice(cats, func(i, j int) bool {
				indexI, existsI := idToIndex[cats[i].Id]
				indexJ, existsJ := idToIndex[cats[j].Id]

				// 如果两个ID都在指定列表中，则按指定顺序排序
				if existsI && existsJ {
					return indexI < indexJ
				}
				// 如果只有i在列表中，则i排在前面
				if existsI && !existsJ {
					return true
				}
				// 如果只有j在列表中，则j排在前面
				if !existsI && existsJ {
					return false
				}
				// 如果都不在列表中，则保持原有顺序
				return i < j
			})
			for _, cat := range cats {
				cat.Link = w.GetUrl("category", cat, 0)
				tmpResult = append(tmpResult, &model.Archive{
					Type:        "category",
					Id:          int64(cat.Id),
					CreatedTime: cat.CreatedTime,
					UpdatedTime: cat.UpdatedTime,
					Title:       cat.Title,
					SeoTitle:    cat.SeoTitle,
					UrlToken:    cat.UrlToken,
					Keywords:    cat.Keywords,
					Description: cat.Description,
					ModuleId:    cat.ModuleId,
					CategoryId:  cat.ParentId,
					Images:      cat.Images,
					Logo:        cat.Logo,
					Link:        cat.Link,
					Thumb:       cat.Thumb,
					Sort:        cat.Sort,
				})
			}
		}
		if len(searchTagIds) > 0 {
			tags := w.GetTagsByIds(searchTagIds)
			// 将tags 按 searchTagIds 顺序排列
			idToIndex := make(map[uint]int)
			// 建立ID到索引的映射关系
			for i, id := range searchTagIds {
				idToIndex[id] = i
			}

			// 按照映射的索引进行排序
			sort.Slice(tags, func(i, j int) bool {
				indexI, existsI := idToIndex[tags[i].Id]
				indexJ, existsJ := idToIndex[tags[j].Id]

				// 如果两个ID都在指定列表中，则按指定顺序排序
				if existsI && existsJ {
					return indexI < indexJ
				}
				// 如果只有i在列表中，则i排在前面
				if existsI && !existsJ {
					return true
				}
				// 如果只有j在列表中，则j排在前面
				if !existsI && existsJ {
					return false
				}
				// 如果都不在列表中，则保持原有顺序
				return i < j
			})
			for _, tag := range tags {
				tag.Link = w.GetUrl("tag", tag, 0)
				tag.GetThumb(w.PluginStorage.StorageUrl, w.GetDefaultThumb(int(tag.Id)))
				tmpResult = append(tmpResult, &model.Archive{
					Type:        "tag",
					Id:          int64(tag.Id),
					CreatedTime: tag.CreatedTime,
					UpdatedTime: tag.UpdatedTime,
					Title:       tag.Title,
					SeoTitle:    tag.SeoTitle,
					UrlToken:    tag.UrlToken,
					Keywords:    tag.Keywords,
					Description: tag.Description,
					Link:        tag.Link,
					Logo:        tag.Logo,
					Thumb:       tag.Thumb,
				})
			}
		}
		ops := func(tx *gorm.DB) *gorm.DB {
			if req.AuthorId > 0 {
				tx = tx.Where("user_id = ?", req.AuthorId)
			}
			if req.ParentId > 0 {
				tx = tx.Where("parent_id = ?", req.ParentId)
			}
			if req.PlaceId > 0 {
				if req.Child {
					// 与分类的 child 语义一致：默认包含当前分站及其所有启用的下级分站，
					// 让上级分站（如省站）的一个列表就能聚合下级城市/区县分站的内容并统一分页计数。
					// 只要精确匹配当前分站时传 child=false。
					placeIds := append([]uint{uint(req.PlaceId)}, w.GetSubPlaceIds(uint(req.PlaceId), nil)...)
					if len(placeIds) == 1 {
						tx = tx.Where("place_id = ?", placeIds[0])
					} else {
						tx = tx.Where("place_id IN (?)", placeIds)
					}
				} else {
					tx = tx.Where("place_id = ?", req.PlaceId)
				}
			}
			if req.ModuleId > 0 {
				tx = tx.Where("module_id = ?", req.ModuleId)
			}
			if req.ProductType > 0 {
				// 3.8.0 起 product_type 只在 archive_products（archives 的列已删）。
				// LEFT JOIN + IFNULL 保住"普通商品没有侧表行"的情况，见
				// manageController/archive.go 同一处判断的说明。
				tx = tx.Joins("LEFT JOIN archive_products ON archive_products.archive_id = archives.id").
					Where("COALESCE(archive_products.product_type, 1) = ?", req.ProductType)
			}
			if req.Flag != "" {
				tx = tx.Joins("INNER JOIN archive_flags ON archives.id = archive_flags.archive_id and archive_flags.flag = ?", req.Flag)
			} else if len(req.ExcludeFlags) > 0 {
				tx = tx.Joins("LEFT JOIN archive_flags ON archives.id = archive_flags.archive_id and archive_flags.flag IN (?)", req.ExcludeFlags).Where("archive_flags.archive_id IS NULL")
			}
			needDistinct := false
			if len(req.ExtraFields) > 0 {
				needDistinct = true
				// 先查询module 的字段
				module = w.GetModuleFromCache(uint(req.ModuleId))
				if module != nil && len(module.Fields) > 0 {
					var fields [][2]interface{}
					for _, v := range module.Fields {
						// 如果有筛选条件，从这里开始筛选
						if param, ok := req.ExtraFields[v.FieldName]; ok && param != "" {
							paramValues := strings.Split(fmt.Sprint(param), ",")
							var validValues []string
							for _, val := range paramValues {
								val = strings.TrimSpace(val)
								if val != "" {
									validValues = append(validValues, val)
								}
							}
							if len(validValues) > 1 {
								fields = append(fields, [2]interface{}{dialect.Q(tx, "`"+module.TableName+"`.`"+v.FieldName+"` IN(?)"), validValues})
							} else if len(validValues) == 1 {
								fields = append(fields, [2]interface{}{dialect.Q(tx, "`"+module.TableName+"`.`"+v.FieldName+"` = ?"), validValues[0]})
							}
						}
					}
					if len(fields) > 0 {
						tx = tx.InnerJoins(dialect.Q(tx, fmt.Sprintf("INNER JOIN `%s` on `%s`.id = `archives`.id", module.TableName, module.TableName)))
						for _, field := range fields {
							tx = tx.Where(field[0], field[1])
						}
					}
				}
				// 其它字段，价格字段也在这里，skuOptions字段也在这类
				if tmpPrice, ok := req.ExtraFields["price"]; ok {
					price := fmt.Sprint(tmpPrice)
					price = strings.ReplaceAll(price, "~", "-")
					price = strings.ReplaceAll(price, ",", "-")
					priceItems := strings.Split(price, "-")
					minPrice, _ := strconv.Atoi(priceItems[0])
					maxPrice := 0
					if len(priceItems) > 1 {
						maxPrice, _ = strconv.Atoi(priceItems[1])
					}
					if maxPrice >= minPrice {
						tx = tx.Where("archives.price >= ? AND archives.price <= ?", minPrice, maxPrice)
					} else {
						tx = tx.Where("archives.price >= ?", minPrice)
					}
				} else if tmpv, ok := req.ExtraFields["filter.v.availability"]; ok {
					if tmpv == "1" {
						// in stock
						tx = tx.Where("archives.stock > 0")
					} else {
						// out of stock
						tx = tx.Where("archives.stock <= 0")
					}
				} else {
					// options - use subquery with OR relationship for multiple option filters
					var optionFilters []string
					var optionArgs []interface{}
					for k, v := range req.ExtraFields {
						if strings.HasPrefix(k, "filter.option.") {
							optionName := strings.TrimPrefix(k, "filter.option.")
							optionValues := strings.Split(fmt.Sprint(v), ",")
							var validValues []string
							for _, val := range optionValues {
								val = strings.TrimSpace(val)
								if val != "" {
									validValues = append(validValues, val)
								}
							}
							if len(validValues) > 0 {
								if len(validValues) == 1 {
									optionFilters = append(optionFilters, "(archive_options.title = ? AND archive_option_values.title = ?)")
									optionArgs = append(optionArgs, optionName, validValues[0])
								} else {
									placeholders := strings.Repeat("?,", len(validValues))
									placeholders = placeholders[:len(placeholders)-1]
									optionFilters = append(optionFilters, "(archive_options.title = ? AND archive_option_values.title IN ("+placeholders+"))")
									optionArgs = append(optionArgs, optionName)
									for _, val := range validValues {
										optionArgs = append(optionArgs, val)
									}
								}
							}
						}
					}
					if len(optionFilters) > 0 {
						needDistinct = true
						tx = tx.Joins("INNER JOIN archive_options ON archives.id = archive_options.archive_id")
						tx = tx.Joins("INNER JOIN archive_option_values ON archive_options.id = archive_option_values.option_id")
						tx = tx.Where(strings.Join(optionFilters, " OR "), optionArgs...)
					}
				}
			}
			if w.Content.MultiCategory == 1 || needDistinct || req.Flag != "" || len(req.ExcludeFlags) > 0 || len(req.TagIds) > 0 {
				tx = tx.Group("archives.id")
			}
			if w.Content.MultiCategory == 1 && (len(req.CategoryIds) > 0 || len(req.ExcludeCategoryIds) > 0) {
				tx = tx.Joins("INNER JOIN archive_categories ON archives.id = archive_categories.archive_id")
			}
			if len(req.CategoryIds) > 0 {
				if req.Child {
					var subIds []uint
					for _, v := range req.CategoryIds {
						tmpIds := w.GetSubCategoryIds(uint(v), nil)
						subIds = append(subIds, tmpIds...)
						subIds = append(subIds, uint(v))
					}
					if w.Content.MultiCategory == 1 {
						tx = tx.Where("archive_categories.category_id IN (?)", subIds)
					} else {
						if len(subIds) == 1 {
							tx = tx.Where(dialect.Q(tx, "`category_id` = ?"), subIds[0])
						} else {
							tx = tx.Where(dialect.Q(tx, "`category_id` IN(?)"), subIds)
						}
					}
				} else {
					if w.Content.MultiCategory == 1 {
						tx = tx.Where("archive_categories.category_id IN (?)", req.CategoryIds)
					} else {
						tx = tx.Where(dialect.Q(tx, "`category_id` IN(?)"), req.CategoryIds)
					}
				}
			}
			if len(req.ExcludeCategoryIds) > 0 {
				if w.Content.MultiCategory == 1 {
					tx = tx.Where("archive_categories.category_id NOT IN (?)", req.ExcludeCategoryIds)
				} else {
					tx = tx.Where(dialect.Q(tx, "`category_id` NOT IN (?)"), req.ExcludeCategoryIds)
				}
			}
			if len(req.TagIds) > 0 {
				tx = tx.Joins(dialect.Q(tx, "INNER JOIN `tag_data` as t ON archives.id = t.item_id AND t.`tag_id` IN (?)"), req.TagIds)
			}
			if len(ids) > 0 || fulltextSearch {
				// 如果使用了全文搜索，则使用ids来查询
				tx = tx.Where(dialect.Q(tx, "archives.`id` IN(?)"), ids)
			} else if len(req.Ids) > 0 {
				tx = tx.Where(dialect.Q(tx, "archives.`id` IN(?)"), req.Ids)
			} else if req.Q != "" {
				// 如果文章数量达到10万，则只能匹配开头，否则就模糊搜索
				var allArchives int64
				allArchives = w.GetExplainCount("SELECT id FROM archives")
				if allArchives > 100000 {
					tx = tx.Where(dialect.Like(tx, "`title` like ?"), req.Q+"%")
				} else {
					tx = tx.Where(dialect.Like(tx, "`title` like ?"), "%"+req.Q+"%")
				}
			}
			return tx
		}
		if req.Type != "page" {
			// 如果不是分页，则不查询count
			req.Page = 0
		}
		tmpPage := req.Page
		if fulltextSearch {
			tmpPage = 1
		}
		if req.Order != "" {
			req.Order = ParseOrderBy(req.Order, "archives")
		} else {
			// 默认排序规则
			if w.Content.UseSort == 1 {
				req.Order = dialect.Q(w.DB, "archives.`sort` desc, archives.`created_time` desc")
			} else {
				req.Order = dialect.Q(w.DB, "archives.`created_time` desc")
			}
		}
		draftInt := 0
		if req.Draft {
			draftInt = 1
		}
		archives, total, _ = w.GetArchiveList(ops, req.Order, tmpPage, req.Limit, req.Offset, draftInt)
		if fulltextSearch {
			total = fulltextTotal
		}
		// 如果存在 argIds 或 ids，则按他们的顺序排序
		if len(req.Ids) > 0 || len(ids) > 0 {
			// 创建ID到位置索引的映射
			idToIndex := make(map[int64]int)
			var sortIds []int64

			if len(req.Ids) > 0 {
				sortIds = req.Ids
			} else {
				sortIds = ids
			}
			// 建立ID到索引的映射关系
			for i, id := range sortIds {
				idToIndex[id] = i
			}

			// 按照映射的索引进行排序
			sort.Slice(archives, func(i, j int) bool {
				indexI, existsI := idToIndex[archives[i].Id]
				indexJ, existsJ := idToIndex[archives[j].Id]

				// 如果两个ID都在指定列表中，则按指定顺序排序
				if existsI && existsJ {
					return indexI < indexJ
				}
				// 如果只有i在列表中，则i排在前面
				if existsI && !existsJ {
					return true
				}
				// 如果只有j在列表中，则j排在前面
				if !existsI && existsJ {
					return false
				}
				// 如果都不在列表中，则保持原有顺序
				return i < j
			})
		}
	}
	var combineArchive *model.Archive
	if req.CombineId > 0 {
		combineArchive, _ = w.GetArchiveById(req.CombineId)
	}
	// GetArchiveList 的不分页分支返回的是共享缓存里的同一批指针
	// （provider/archive.go 里 w.Cache.Get(cacheKey, &archives) 只复制切片头，
	// 元素指针是共享的）。下面要改 Password / Link / Flag / Content / Extra /
	// Options 等字段 —— 就地改会把改动写回缓存，让后续请求读到被污染过的对象
	// （比如渲染过的正文、被清掉的密码标记）。先统一拷贝一份。
	archives = cloneArchives(archives)
	var archiveIds = make([]int64, 0, len(archives))
	for i := range archives {
		archiveIds = append(archiveIds, archives[i].Id)
		if len(archives[i].Password) > 0 {
			archives[i].Password = ""
			archives[i].HasPassword = true
		}
		if combineArchive != nil {
			if req.CombineMode == "from" {
				archives[i].Link = w.GetUrl("archive", combineArchive, 0, archives[i])
			} else {
				archives[i].Link = w.GetUrl("archive", archives[i], 0, combineArchive)
			}
		}
	}

	// 读取flags,content,extra
	if len(archiveIds) > 0 {
		frontUrl := w.System.BaseUrl
		if w.System.FrontUrl != "" {
			frontUrl = w.System.FrontUrl
		}
		if req.ShowFlag {
			var flags []*model.ArchiveFlags
			w.DB.WithContext(w.Ctx()).Model(&model.ArchiveFlag{}).Where(dialect.Q(w.DB, "`archive_id` IN (?)"), archiveIds).Select("archive_id", dialect.Of(w.DB).GroupConcat(dialect.Of(w.DB).QuoteIdent("flag"), ",")+" as flags").Group("archive_id").Scan(&flags)
			for i := range archives {
				for _, f := range flags {
					if f.ArchiveId == archives[i].Id {
						archives[i].Flag = f.Flags
						break
					}
				}
			}
		}
		if req.ShowCategory {
			var categoryIds []uint
			for _, archive := range archives {
				categoryIds = append(categoryIds, archive.CategoryId)
			}
			categories := w.GetCacheCategoriesByIds(categoryIds)
			for _, archive := range archives {
				for _, category := range categories {
					if archive.CategoryId == category.Id {
						archive.Category = category
						break
					}
				}
			}
		}
		if req.ShowTag {
			tags := w.GetTagsByItemIds(archiveIds)
			for _, archive := range archives {
				archive.Tags = tags[archive.Id]
			}
		}
		if req.ShowContent {
			var archiveData []model.ArchiveData
			w.DB.WithContext(w.Ctx()).Where(dialect.Q(w.DB, "`id` IN (?)"), archiveIds).Find(&archiveData)
			for i := range archives {
				for _, d := range archiveData {
					if d.Id == archives[i].Id {
						if req.Render {
							d.Content = library.MarkdownToHTML(d.Content, frontUrl, w.Content.FilterOutlink)
						}
						archives[i].Content = d.Content
						break
					}
				}
			}
		}
		if req.ShowExtra && module != nil && len(module.Fields) > 0 {
			for j := range archives {
				archiveParams := w.GetArchiveExtra(archives[j].ModuleId, archives[j].Id, true)
				if len(archiveParams) > 0 {
					var extras = make(map[string]config.CustomField, len(archiveParams))
					for i := range archiveParams {
						param := *archiveParams[i]
						if (param.Value == nil || param.Value == "" || param.Value == 0) &&
							param.Type != config.CustomFieldTypeRadio &&
							param.Type != config.CustomFieldTypeCheckbox &&
							param.Type != config.CustomFieldTypeSelect {
							param.Value = param.Default
						}
						if param.FollowLevel && !archives[j].HasOrdered {
							continue
						}
						if param.Type == config.CustomFieldTypeEditor && req.Render {
							param.Value = library.MarkdownToHTML(fmt.Sprint(param.Value), frontUrl, w.Content.FilterOutlink)
						} else if param.Type == config.CustomFieldTypeArchive {
							// 列表
							arcIds, ok := param.Value.([]int64)
							if !ok && param.Default != "" {
								value, _ := strconv.ParseInt(fmt.Sprint(param.Default), 10, 64)
								if value > 0 {
									arcIds = append(arcIds, value)
								}
							}
							if len(arcIds) > 0 {
								arcs, _, _ := w.GetArchiveList(func(tx *gorm.DB) *gorm.DB {
									return tx.Where(dialect.Q(tx, "archives.`id` IN (?)"), arcIds)
								}, "archives.id ASC", 0, len(arcIds))
								param.Value = arcs
							} else {
								param.Value = nil
							}
						} else if param.Type == config.CustomFieldTypeCategory {
							value, ok := param.Value.(int64)
							if !ok && param.Default != "" {
								value, _ = strconv.ParseInt(fmt.Sprint(param.Default), 10, 64)
							}
							if value > 0 {
								// 共享缓存里的指针不能就地改：拷贝一份再补 Link
								// （GetCacheCategoriesByIds 里也是这么做的，见那里的注释）
								category := CloneCategory(w.GetCategoryFromCache(uint(value)))
								if category != nil {
									if category.Link == "" {
										category.Link = w.GetUrl("category", category, 0)
									}
									param.Value = category
								} else {
									param.Value = nil
								}
							} else {
								param.Value = nil
							}
						}
						extras[i] = param
					}
					archives[j].Extra = extras
				}
			}
		}
		if req.ShowSkus {
			for j, archive := range archives {
				if archive.OptionType > 0 {
					skuInfo, _ := w.ApiGetSku(&request.ApiArchiveRequest{Id: archive.Id, UserId: req.UserId})
					archives[j].Options = skuInfo.Options
					if archive.OptionType == config.OptionTypeCombine {
						archives[j].Skus = skuInfo.Skus
					}
				}
			}
		} else if req.ShowOptions {
			for j, archive := range archives {
				options, _ := w.GetArchiveOptions(archive.Id)
				archives[j].Options = options
			}
		}
		if req.ShowWholesaleRules {
			for j, archive := range archives {
				rules, _ := w.GetArchiveWholesaleRules(archive.Id)
				archives[j].WholesaleRules = rules
			}
		}
		if req.UserId > 0 {
			// 读取 favorite
			var archiveFavorites []*model.ArchiveFavorite
			w.DB.Model(&model.ArchiveFavorite{}).Where("archive_id IN(?) and user_id = ?", archiveIds, req.UserId).Find(&archiveFavorites)
			for j, archive := range archives {
				for _, favorite := range archiveFavorites {
					if archive.Id == favorite.ArchiveId {
						archives[j].IsFavorite = true
						break
					}
				}
			}
		}
	}

	tmpResult = append(archives, tmpResult...)

	// 列表模式（不分页）下 provider 不做 COUNT，total 的语义是「本次返回的条数」。
	// 但 GetArchiveList 的非分页分支在冷缓存时 total 还没赋值（=0）、热缓存时才是
	// len(archives) —— 同一个查询冷热两次返回的 total 不一样。
	// 这里统一成「不少于本次返回的条数」，把冷热差异抹平。
	// 分页模式下 total 是真实 COUNT，恒 ≥ len(archives)，不会被这条改坏。
	if total < int64(len(tmpResult)) {
		total = int64(len(tmpResult))
	}

	return tmpResult, total
}

func (w *Website) ApiGetFilters(req *request.ApiFilterRequest) ([]response.FilterGroup, error) {
	module := w.GetModuleFromCache(uint(req.ModuleId))
	if module == nil {
		return nil, errors.New("module not found")
	}

	if req.AllText == "" {
		req.AllText = w.TplTr("All")
	}
	if req.AllText == "false" || req.ShowAll == false {
		req.AllText = ""
	}

	// 只有有多项选择的才能进行筛选，如 单选，多选，下拉，并且不是跟随阅读等级
	var newParams = make(url.Values)
	if len(req.UrlParams) > 0 {
		for k, v := range req.UrlParams {
			if k == "page" {
				continue
			}
			newParams.Set(k, v)
		}
	}
	newQuery := newParams.Encode()
	urlMatch := ""
	var matchData interface{}
	if req.CategoryId > 0 {
		category := w.GetCategoryFromCache(uint(req.CategoryId))
		if category != nil {
			matchData = category
			urlMatch = "category"
		}
	} else {
		matchData = module
		urlMatch = "archiveIndex"
	}

	urlPatten := w.GetUrl(urlMatch, matchData, 1)
	if strings.Contains(urlPatten, "?") {
		urlPatten += "&"
	} else {
		urlPatten += "?"
	}

	// 只有有多项选择的才能进行筛选，如 单选，多选，下拉
	var filterFields []config.CustomField
	var filterGroups []response.FilterGroup

	if len(module.Fields) > 0 {
		for _, v := range module.Fields {
			if v.IsFilter {
				filterFields = append(filterFields, v)
			}
		}

		// 所有参数的url都附着到query中
		for _, v := range filterFields {
			values := v.SplitContent()
			if len(values) == 0 {
				continue
			}
			var tmpUrlParam = map[string]bool{}
			if req.UrlParams != nil && req.UrlParams[v.FieldName] != "" {
				tmpData := strings.Split(req.UrlParams[v.FieldName], ",")
				for _, v := range tmpData {
					tmpUrlParam[v] = true
				}
			}

			var filterItems []response.FilterItem
			if req.AllText != "" {
				tmpParams, _ := url.ParseQuery(newQuery)
				tmpParams.Set(v.FieldName, "")
				isCurrent := false
				if len(tmpUrlParam) == 0 {
					isCurrent = true
				}
				// 需要插入 全部 标签
				filterItems = append(filterItems, response.FilterItem{
					Label:     req.AllText,
					Value:     "",
					Link:      urlPatten + tmpParams.Encode(),
					IsCurrent: isCurrent,
				})
			}
			for _, val := range values {
				tmpParams, _ := url.ParseQuery(newQuery)
				tmpParams.Set(v.FieldName, val)
				isCurrent := false
				if tmpUrlParam[val] {
					isCurrent = true
				}
				filterItems = append(filterItems, response.FilterItem{
					Label:     val,
					Value:     val,
					Link:      urlPatten + tmpParams.Encode(),
					IsCurrent: isCurrent,
				})
			}
			filterGroups = append(filterGroups, response.FilterGroup{
				Name:      v.Name,
				FieldName: v.FieldName,
				Items:     filterItems,
			})
		}
	}
	// 产品筛选，有sku（类型判定走 modules.kind，不再硬编码 id==2）
	if req.ModuleId > 0 && w.IsProductModule(uint(req.ModuleId)) {
		optionsFilter := w.GetArchiveOptionsFilter()
		for k, v := range optionsFilter {
			var tmpUrlParam = map[string]bool{}
			if req.UrlParams != nil && req.UrlParams[v.FieldName] != "" {
				tmpData := strings.Split(req.UrlParams[v.FieldName], ",")
				for _, v := range tmpData {
					tmpUrlParam[v] = true
				}
			}
			for k2, v2 := range v.Items {
				tmpParams, _ := url.ParseQuery(newQuery)
				tmpParams.Set(v.FieldName, v2.Label)
				isCurrent := false
				if tmpUrlParam[v2.Label] {
					isCurrent = true
				}
				optionsFilter[k].Items[k2].IsCurrent = isCurrent
				optionsFilter[k].Items[k2].Link = urlPatten + tmpParams.Encode()
			}
			if req.AllText != "" {
				tmpParams, _ := url.ParseQuery(newQuery)
				tmpParams.Set(v.FieldName, "")
				isCurrent := false
				if len(tmpUrlParam) == 0 {
					isCurrent = true
				}
				// 需要插入 全部 标签
				filterItem := response.FilterItem{
					Label:     req.AllText,
					Value:     "",
					Link:      urlPatten + tmpParams.Encode(),
					IsCurrent: isCurrent,
				}
				v.Items = append(v.Items, response.FilterItem{})
				copy(v.Items[1:], v.Items)
				v.Items[0] = filterItem
			}
		}
		filterGroups = append(filterGroups, optionsFilter...)
	}
	if req.ShowPrice {
		// maxPrice
		var maxPrice int64
		w.DB.Model(model.Archive{}).Select("max(price)").Scan(&maxPrice)
		var maxPrice2 int64
		w.DB.Model(model.ArchiveSku{}).Select("max(price)").Scan(&maxPrice2)
		if maxPrice2 > maxPrice {
			maxPrice = maxPrice2
		}
		tmpParams, _ := url.ParseQuery(newQuery)
		tmpParams.Set("price", req.UrlParams["price"])
		// 把价格范围分成5份
		filterGroups = append(filterGroups, response.FilterGroup{
			Name:      "Price",
			FieldName: "price",
			Range: &response.FilterRange{
				Max:   int64(math.Ceil(float64(maxPrice) / 100)),
				Min:   0,
				Value: req.UrlParams["price"],
				Link:  urlPatten + tmpParams.Encode(),
			},
		})
	}
	if req.ShowCategory {
		categories := w.GetCategoriesFromCache(uint(req.ModuleId), uint(req.ParentId), config.CategoryTypeArchive, false)
		var categoryItems []response.FilterItem
		for _, v := range categories {
			v.Link = w.GetUrl("category", v, 0)
			categoryItems = append(categoryItems, response.FilterItem{
				Label:     v.Title,
				Value:     strconv.Itoa(int(v.Id)),
				Link:      v.Link,
				IsCurrent: v.Id == uint(req.CategoryId),
			})
		}
		filterGroups = append(filterGroups, response.FilterGroup{
			Name:      "Category",
			FieldName: "category",
			Items:     categoryItems,
		})
	}
	if req.ShowAvailability {
		filterGroups = append(filterGroups, response.FilterGroup{
			Name:      "Availability",
			FieldName: "filter.v.availability",
			Items: []response.FilterItem{
				{
					Label:     "In Stock",
					Value:     "1",
					Link:      urlPatten + "filter.v.availability=1",
					IsCurrent: strings.Contains(req.UrlParams["filter.v.availability"], "1"),
				},
				{
					Label:     "Out of Stock",
					Value:     "0",
					Link:      urlPatten + "filter.v.availability=0",
					IsCurrent: strings.Contains(req.UrlParams["filter.v.availability"], "0"),
				},
			},
		})
	}

	return filterGroups, nil
}

func (w *Website) ApiGetArchiveParams(req *request.ApiArchiveRequest) ([]config.CustomField, error) {
	var archive *model.Archive
	var err error
	if req.Id > 0 {
		archive = w.GetArchiveByIdFromCache(req.Id)
	}
	if req.UrlToken != "" {
		// 处理特殊的 prev and next
		if req.UrlToken == "prev" || req.UrlToken == "next" {
			if archive == nil {
				return nil, errors.New("no archive found")
			}
			if req.UrlToken == "prev" {
				archive, err = w.GetPreviousArchive(int64(archive.CategoryId), archive.Id)
				if err != nil {
					return nil, err
				}
			} else {
				archive, err = w.GetNextArchive(int64(archive.CategoryId), archive.Id)
				if err != nil {
					return nil, err
				}
			}
		} else {
			archive, err = w.GetArchiveByUrlToken(req.UrlToken)
		}
	}
	if archive == nil {
		return nil, errors.New("no archive found")
	}

	archiveParams := w.GetArchiveExtra(archive.ModuleId, archive.Id, true)
	// if read level larger than 0, then need to check permission
	if req.UserId > 0 {
		archive = w.CheckArchiveHasOrder(req.UserId, archive, req.UserGroup)
		if archive.Price > 0 {
			discount, _ := w.GetUserDiscount(req.UserId, req.UserInfo)
			if discount > 0 {
				archive.FavorablePrice = archive.Price * discount / 100
			}
		}
	}
	frontUrl := w.System.BaseUrl
	if w.System.FrontUrl != "" {
		frontUrl = w.System.FrontUrl
	}
	var extras = make(map[string]config.CustomField, len(archiveParams))
	if len(archiveParams) > 0 {
		for i := range archiveParams {
			param := *archiveParams[i]
			if (param.Value == nil || param.Value == "" || param.Value == 0) &&
				param.Type != config.CustomFieldTypeRadio &&
				param.Type != config.CustomFieldTypeCheckbox &&
				param.Type != config.CustomFieldTypeSelect {
				param.Value = param.Default
			}
			if param.FollowLevel && !archive.HasOrdered {
				continue
			}
			if param.Type == config.CustomFieldTypeEditor && req.Render {
				param.Value = library.MarkdownToHTML(fmt.Sprint(param.Value), frontUrl, w.Content.FilterOutlink)
			} else if param.Type == config.CustomFieldTypeArchive {
				// 列表
				arcIds, ok := param.Value.([]int64)
				if !ok && param.Default != "" {
					value, _ := strconv.ParseInt(fmt.Sprint(param.Default), 10, 64)
					if value > 0 {
						arcIds = append(arcIds, value)
					}
				}
				if len(arcIds) > 0 {
					archives, _, _ := w.GetArchiveList(func(tx *gorm.DB) *gorm.DB {
						return tx.Where(dialect.Q(tx, "archives.`id` IN (?)"), arcIds)
					}, "archives.id ASC", 0, len(arcIds))
					param.Value = archives
				} else {
					param.Value = nil
				}
			} else if param.Type == config.CustomFieldTypeCategory {
				value, ok := param.Value.(int64)
				if !ok && param.Default != "" {
					value, _ = strconv.ParseInt(fmt.Sprint(param.Default), 10, 64)
				}
				if value > 0 {
					// 共享缓存里的指针不能就地改：拷贝一份再补 Link
					// （GetCacheCategoriesByIds 里也是这么做的，见那里的注释）
					category := CloneCategory(w.GetCategoryFromCache(uint(value)))
					if category != nil {
						if category.Link == "" {
							category.Link = w.GetUrl("category", category, 0)
						}
						param.Value = category
					} else {
						param.Value = nil
					}
				} else {
					param.Value = nil
				}
			}
			extras[i] = param
		}
	}

	var extraFields []config.CustomField
	module := w.GetModuleFromCache(archive.ModuleId)
	if module != nil && len(module.Fields) > 0 {
		for _, v := range module.Fields {
			extraFields = append(extraFields, extras[v.FieldName])
		}
	}

	return extraFields, nil
}

func (w *Website) ApiGetSku(req *request.ApiArchiveRequest) (*SkuResponse, error) {
	var archive *model.Archive
	var err error
	if req.Id > 0 {
		archive = w.GetArchiveByIdFromCache(req.Id)
	}
	if req.UrlToken != "" {
		// 处理特殊的 prev and next
		if req.UrlToken == "prev" || req.UrlToken == "next" {
			if archive == nil {
				return nil, errors.New("no archive found")
			}
			if req.UrlToken == "prev" {
				archive, err = w.GetPreviousArchive(int64(archive.CategoryId), archive.Id)
				if err != nil {
					return nil, err
				}
			} else {
				archive, err = w.GetNextArchive(int64(archive.CategoryId), archive.Id)
				if err != nil {
					return nil, err
				}
			}
		} else {
			archive, err = w.GetArchiveByUrlToken(req.UrlToken)
		}
	}
	if archive == nil {
		return nil, errors.New("no archive found")
	}

	archive.GetThumb(w.PluginStorage.StorageUrl, w.Content.DefaultThumb)
	var skuResp = SkuResponse{
		Id:             archive.Id,
		Title:          archive.Title,
		Thumb:          archive.Thumb,
		Currency:       w.Currency.Currency,
		CurrencySymbol: w.Currency.Symbol,
		Price:          archive.Price,
		MinPrice:       archive.Price,
		MaxPrice:       archive.Price,
		HasSku:         false,
		UserLimit:      0,
		QuotaUsed:      0,
		OrderCount:     0,
		Stock:          archive.Stock,
		OptionType:     archive.OptionType,
		Options:        nil,
		Skus:           nil,
	}
	// 读取options
	options, _ := w.GetArchiveOptions(archive.Id)
	skus, _ := w.GetArchiveSkus(archive.Id)
	if len(skus) > 0 {
		skuResp.HasSku = true
	}
	skuResp.Options = options
	for i, sku := range skus {
		var values []model.ArchiveOptionValue
		symbols := strings.Split(sku.Symbol, "-")
		for _, sv := range symbols {
			symbol, _ := strconv.ParseInt(sv, 10, 64)
			for _, opt := range options {
				for _, vv := range opt.Values {
					if vv.Id == symbol {
						values = append(values, vv)
						break
					}
				}
			}
		}
		skus[i].Values = values
		if skus[i].Logo == "" {
			for _, v := range values {
				if v.Logo != "" {
					skus[i].Logo = v.Logo
					skus[i].Thumb = v.Thumb
					break
				}
			}
		}
		if skuResp.MinPrice > skus[i].Price {
			skuResp.MinPrice = skus[i].Price
		}
		if skuResp.MaxPrice < skus[i].Price {
			skuResp.MaxPrice = skus[i].Price
		}
		// link
		skus[i].Thumb = skus[i].GetThumb(w.PluginStorage.StorageUrl, w.Content.DefaultThumb)
		skus[i].Link = w.GetUrl("archive", archive, 0, skus[i])
	}
	skuResp.Skus = skus
	if req.UserId > 0 {
		// 限购
		// todo 暂时不处理
	}
	if archive.ProductType == config.ProductTypeWholesale {
		wholesaleRules, _ := w.GetArchiveWholesaleRules(archive.Id)
		skuResp.WholesaleRules = wholesaleRules
	}

	return &skuResp, nil
}

// CloneCategory 返回分类的副本，供调用方就地改字段而不污染共享缓存。
//
// GetCategoriesFromCache / GetCategoryFromCache 返回的是共享缓存切片里的指针
// （library/memoryCache.go 的 Get 只复制切片头，元素指针是共享的），
// 直接改字段会让所有消费者（REST 接口、模板标签、其它 GraphQL 查询）
// 都看到被改过的对象。
//
// Images 是切片，浅拷贝仍共享底层数组，而 model.Category.GetThumb 会就地改它
// （拼 storageUrl 前缀），所以这里一并复制。
func CloneCategory(category *model.Category) *model.Category {
	if category == nil {
		return nil
	}
	cp := *category
	if len(category.Images) > 0 {
		images := make(pq.StringArray, len(category.Images))
		copy(images, category.Images)
		cp.Images = images
	}
	return &cp
}

// cloneArchives 复制文章指针列表，避免就地改写共享缓存里的对象。
//
// GetArchiveList 的列表分支（不分页）返回的是缓存里的同一批指针
// （w.Cache.Get(cacheKey, &archives) 只复制切片头，元素指针共享），
// 下面要改 Password / Link / Content / Extra / Options 等字段 ——
// 就地改会把改动写回缓存，让后续请求读到被污染过的对象。
//
// 浅拷贝足够：这里改的都是值类型字段或整体替换（map / slice 字段是重新赋值，
// 不是改内部元素）。GetArchiveList 有二十来个调用方，不改它的签名与返回语义，
// 需要拷贝的地方在这一层做。
func cloneArchives(archives []*model.Archive) []*model.Archive {
	if len(archives) == 0 {
		return archives
	}
	out := make([]*model.Archive, len(archives))
	for i, archive := range archives {
		if archive == nil {
			continue
		}
		cp := *archive
		out[i] = &cp
	}
	return out
}

func (w *Website) ApiGetCategory(req *request.ApiCategoryRequest) (*model.Category, error) {
	var category *model.Category

	if req.Id > 0 {
		category = w.GetCategoryFromCache(uint(req.Id))
	} else if req.UrlToken != "" {
		// 处理特殊的 prev and next
		category = w.GetCategoryFromCacheByToken(req.UrlToken)
	}
	if category == nil {
		return nil, errors.New("no category found")
	}
	// 拿到的是共享缓存里的指针，先拷贝再改：下面会把渲染过的 Content、
	// 处理过的 Extra、算出来的 Link / Thumb 写回去 —— 就地改会污染缓存，
	// 让别的请求读到渲染过的内容。
	category = CloneCategory(category)
	if category.Link == "" {
		category.Link = w.GetUrl("category", category, 0)
	}
	frontUrl := w.System.BaseUrl
	if w.System.FrontUrl != "" {
		frontUrl = w.System.FrontUrl
	}
	category.Thumb = category.GetThumb(w.PluginStorage.StorageUrl, w.GetDefaultThumb(int(category.Id)))
	// convert markdown to html
	if req.Render {
		category.Content = library.MarkdownToHTML(category.Content, frontUrl, w.Content.FilterOutlink)
	}
	category.Content = w.ReplaceContentUrl(category.Content, true)
	// extra replace
	if category.Extra != nil {
		module := w.GetModuleFromCache(category.ModuleId)
		if module != nil && len(module.CategoryFields) > 0 {
			categoryExtra := map[string]interface{}{}
			for _, field := range module.CategoryFields {
				categoryExtra[field.FieldName] = category.Extra[field.FieldName]
				if (categoryExtra[field.FieldName] == nil || categoryExtra[field.FieldName] == "" || categoryExtra[field.FieldName] == 0) &&
					field.Type != config.CustomFieldTypeRadio &&
					field.Type != config.CustomFieldTypeCheckbox &&
					field.Type != config.CustomFieldTypeSelect {
					// default
					categoryExtra[field.FieldName] = field.Content
				}
				if (field.Type == config.CustomFieldTypeImage || field.Type == config.CustomFieldTypeFile || field.Type == config.CustomFieldTypeEditor) &&
					categoryExtra[field.FieldName] != nil {
					value, ok2 := categoryExtra[field.FieldName].(string)
					if ok2 {
						if field.Type == config.CustomFieldTypeEditor && req.Render {
							value = library.MarkdownToHTML(value, frontUrl, w.Content.FilterOutlink)
						}
						categoryExtra[field.FieldName] = w.ReplaceContentUrl(value, true)
					}
				} else if field.Type == config.CustomFieldTypeImages && categoryExtra[field.FieldName] != nil {
					if val, ok := categoryExtra[field.FieldName].([]interface{}); ok {
						// 复制一份再改：val 是共享缓存里那个 Extra map 里的切片，
						// 就地改元素会写回缓存。
						newVal := make([]interface{}, len(val))
						copy(newVal, val)
						for j, v2 := range newVal {
							v2s, _ := v2.(string)
							newVal[j] = w.ReplaceContentUrl(v2s, true)
						}
						categoryExtra[field.FieldName] = newVal
					}
				} else if field.Type == config.CustomFieldTypeTexts && categoryExtra[field.FieldName] != nil {
					categoryExtra[field.FieldName] = w.FormatCustomFieldTexts(categoryExtra[field.FieldName], true)
				} else if field.Type == config.CustomFieldTypeTimeline && categoryExtra[field.FieldName] != nil {
					var val config.TimelineField
					_ = json.Unmarshal([]byte(fmt.Sprint(categoryExtra[field.FieldName])), &val)
					categoryExtra[field.FieldName] = val
				} else if field.Type == config.CustomFieldTypeArchive && categoryExtra[field.FieldName] != nil {
					// 列表
					var arcIds []int64
					buf, _ := json.Marshal(categoryExtra[field.FieldName])
					_ = json.Unmarshal(buf, &arcIds)
					if len(arcIds) == 0 && field.Content != "" {
						value, _ := strconv.ParseInt(fmt.Sprint(field.Content), 10, 64)
						if value > 0 {
							arcIds = append(arcIds, value)
						}
					}
					if len(arcIds) > 0 {
						archives, _, _ := w.GetArchiveList(func(tx *gorm.DB) *gorm.DB {
							return tx.Where(dialect.Q(tx, "archives.`id` IN (?)"), arcIds)
						}, "archives.id ASC", 0, len(arcIds))
						categoryExtra[field.FieldName] = archives
					} else {
						categoryExtra[field.FieldName] = nil
					}
				} else if field.Type == config.CustomFieldTypeCategory {
					value, err := strconv.ParseInt(fmt.Sprint(categoryExtra[field.FieldName]), 10, 64)
					if err != nil && field.Content != "" {
						value, _ = strconv.ParseInt(fmt.Sprint(field.Content), 10, 64)
					}
					if value > 0 {
						// 同样是共享缓存里的指针：拷贝一份再补 Link
						category := CloneCategory(w.GetCategoryFromCache(uint(value)))
						if category != nil {
							if category.Link == "" {
								category.Link = w.GetUrl("category", category, 0)
							}
							categoryExtra[field.FieldName] = category
						} else {
							categoryExtra[field.FieldName] = nil
						}
					} else {
						categoryExtra[field.FieldName] = nil
					}
				}
			}
			category.Extra = categoryExtra
		}
	}

	return category, nil
}

func (w *Website) ApiGetCategories(req *request.ApiCategoryListRequest) ([]*model.Category, int64) {

	categoryList := w.GetCategoriesFromCache(uint(req.ModuleId), uint(req.ParentId), config.CategoryTypeArchive, req.All)
	var total int64 = int64(len(categoryList))
	var resultList []*model.Category
	for i := 0; i < len(categoryList); i++ {
		if req.Offset > i {
			continue
		}
		if req.Limit > 0 && i >= (req.Limit+req.Offset) {
			break
		}
		// 共享缓存里的指针不能就地改：改一次，所有消费者看到的都是被改过的对象。
		// 先做结构体拷贝再改，resultList 里放的是拷贝的指针。
		item := CloneCategory(categoryList[i])
		item.GetThumb(w.PluginStorage.StorageUrl, w.GetDefaultThumb(int(item.Id)))
		item.Link = w.GetUrl("category", item, 0)
		item.IsCurrent = false
		resultList = append(resultList, item)
	}

	return resultList, total
}

func (w *Website) ApiGetTag(req *request.ApiTagRequest) (*model.Tag, error) {
	var tagDetail *model.Tag
	var err error
	if req.Id > 0 {
		tagDetail, err = w.GetTagById(uint(req.Id))
	} else if req.UrlToken != "" {
		// 处理特殊的 prev and next
		tagDetail, err = w.GetTagByUrlToken(req.UrlToken)
	}
	if err != nil {
		return nil, errors.New("no tag found")
	}

	frontUrl := w.System.BaseUrl
	if w.System.FrontUrl != "" {
		frontUrl = w.System.FrontUrl
	}
	tagDetail.Link = w.GetUrl("tag", tagDetail, 0)
	tagDetail.GetThumb(w.PluginStorage.StorageUrl, w.GetDefaultThumb(int(tagDetail.Id)))
	tagContent, err := w.GetTagContentById(tagDetail.Id)
	if err == nil {
		tagDetail.Content = tagContent.Content
		// convert markdown to html
		if req.Render {
			tagDetail.Content = library.MarkdownToHTML(tagDetail.Content, frontUrl, w.Content.FilterOutlink)
		}
		tagDetail.Extra = tagContent.Extra
		if tagDetail.Extra != nil {
			fields := w.GetTagFields()
			if len(fields) > 0 {
				for _, field := range fields {
					if (tagDetail.Extra[field.FieldName] == nil || tagDetail.Extra[field.FieldName] == "" || tagDetail.Extra[field.FieldName] == 0) &&
						field.Type != config.CustomFieldTypeRadio &&
						field.Type != config.CustomFieldTypeCheckbox &&
						field.Type != config.CustomFieldTypeSelect {
						// default
						tagDetail.Extra[field.FieldName] = field.Content
					}
					if (field.Type == config.CustomFieldTypeImage || field.Type == config.CustomFieldTypeFile || field.Type == config.CustomFieldTypeEditor) &&
						tagDetail.Extra[field.FieldName] != nil {
						value, ok2 := tagDetail.Extra[field.FieldName].(string)
						if ok2 {
							if field.Type == config.CustomFieldTypeEditor && req.Render {
								value = library.MarkdownToHTML(value, frontUrl, w.Content.FilterOutlink)
							}
							tagDetail.Extra[field.FieldName] = w.ReplaceContentUrl(value, true)
						}
					}
					if field.Type == config.CustomFieldTypeImages && tagDetail.Extra[field.FieldName] != nil {
						if val, ok := tagDetail.Extra[field.FieldName].([]interface{}); ok {
							for j, v2 := range val {
								v2s, _ := v2.(string)
								val[j] = w.ReplaceContentUrl(v2s, true)
							}
							tagDetail.Extra[field.FieldName] = val
						}
					} else if field.Type == config.CustomFieldTypeTexts && tagDetail.Extra[field.FieldName] != nil {
						tagDetail.Extra[field.FieldName] = w.FormatCustomFieldTexts(tagDetail.Extra[field.FieldName], true)
					} else if field.Type == config.CustomFieldTypeTimeline && tagDetail.Extra[field.FieldName] != nil {
						var val config.TimelineField
						_ = json.Unmarshal([]byte(fmt.Sprint(tagDetail.Extra[field.FieldName])), &val)
						tagDetail.Extra[field.FieldName] = val
					} else if field.Type == config.CustomFieldTypeArchive && tagDetail.Extra[field.FieldName] != nil {
						// 列表
						var arcIds []int64
						buf, _ := json.Marshal(tagDetail.Extra[field.FieldName])
						_ = json.Unmarshal(buf, &arcIds)
						if len(arcIds) == 0 && field.Content != "" {
							value, _ := strconv.ParseInt(fmt.Sprint(field.Content), 10, 64)
							if value > 0 {
								arcIds = append(arcIds, value)
							}
						}
						if len(arcIds) > 0 {
							archives, _, _ := w.GetArchiveList(func(tx *gorm.DB) *gorm.DB {
								return tx.Where(dialect.Q(tx, "archives.`id` IN (?)"), arcIds)
							}, "archives.id ASC", 0, len(arcIds))
							tagDetail.Extra[field.FieldName] = archives
						} else {
							tagDetail.Extra[field.FieldName] = nil
						}
					} else if field.Type == config.CustomFieldTypeCategory {
						value, err := strconv.ParseInt(fmt.Sprint(tagDetail.Extra[field.FieldName]), 10, 64)
						if err != nil && field.Content != "" {
							value, _ = strconv.ParseInt(fmt.Sprint(field.Content), 10, 64)
						}
						if value > 0 {
							// 共享缓存里的指针不能就地改：拷贝一份再补 Link
							// （GetCacheCategoriesByIds 里也是这么做的，见那里的注释）
							category := CloneCategory(w.GetCategoryFromCache(uint(value)))
							if category != nil {
								if category.Link == "" {
									category.Link = w.GetUrl("category", category, 0)
								}
								tagDetail.Extra[field.FieldName] = category
							} else {
								tagDetail.Extra[field.FieldName] = nil
							}
						} else {
							tagDetail.Extra[field.FieldName] = nil
						}
					}
				}
			}
		}
	}

	return tagDetail, nil
}

func (w *Website) ApiGetTags(req *request.ApiTagListRequest) ([]*model.Tag, int64) {
	if req.Type == "page" {
		if req.Page > 1 {
			req.Offset = (req.Page - 1) * req.Limit
		}
	}
	var categoryIds []uint
	for _, v := range req.CategoryIds {
		categoryIds = append(categoryIds, uint(v))
	}

	// 只有 page 模式需要精确总数；list 模式跳过 count，避免全表扫描。
	tagList, total, _ := w.GetTagList(req.ItemId, "", categoryIds, req.Letter, req.Offset, req.Limit, req.Type == "page", req.Order)
	for i := range tagList {
		tagList[i].Link = w.GetUrl("tag", tagList[i], 0)
		tagList[i].GetThumb(w.PluginStorage.StorageUrl, w.GetDefaultThumb(int(tagList[i].Id)))
	}

	return tagList, total
}

func (w *Website) ApiGetPlace(req *request.ApiPlaceRequest) (*model.Place, error) {
	var place *model.Place

	if req.Id > 0 {
		place = w.GetPlaceFromCache(uint(req.Id))
	} else if req.UrlToken != "" {
		// 处理特殊的 prev and next
		place = w.GetPlaceFromCacheByToken(req.UrlToken)
	}
	if place == nil {
		return nil, errors.New("no place found")
	}

	place = w.HydratePlaceDetail(place)

	frontUrl := w.System.BaseUrl
	if w.System.FrontUrl != "" {
		frontUrl = w.System.FrontUrl
	}
	place.Thumb = place.GetThumb(w.PluginStorage.StorageUrl, w.GetDefaultThumb(int(place.Id)))
	// convert markdown to html
	if req.Render {
		place.Content = library.MarkdownToHTML(place.Content, frontUrl, w.Content.FilterOutlink)
	}
	place.Content = w.ReplaceContentUrl(place.Content, true)
	// extra replace
	if place.Extra != nil {
		placeFields := w.PluginPlace.Fields
		if len(placeFields) > 0 {
			extraData := ProcessExtra(place.Extra, placeFields, w, req.Render, "")
			place.Extra = extraData
		}
	}

	return place, nil
}

func (w *Website) ApiGetPlaces(req *request.ApiPlaceListRequest) ([]model.Place, int64) {

	placeList := w.GetPlacesFromCache(uint(req.ParentId), req.All)
	var total int64 = int64(len(placeList))
	var resultList []model.Place
	for i := range placeList {
		if req.Offset > i {
			continue
		}
		if req.Limit > 0 && i >= (req.Limit+req.Offset) {
			break
		}
		tmpPlace := *placeList[i]
		tmpPlace.Content = ""
		tmpPlace.Extra = nil
		tmpPlace.GetThumb(w.PluginStorage.StorageUrl, w.GetDefaultThumb(int(tmpPlace.Id)))
		if tmpPlace.Link == "" {
			tmpPlace.Link = w.GetUrl(PatternPlace, &tmpPlace, 0)
		}
		tmpPlace.IsCurrent = false
		resultList = append(resultList, tmpPlace)
	}

	return resultList, total
}

var (
	// 排序子句只接受列名（可带表前缀、可带反引号）与 asc/desc。
	// 引号、括号、注释、|| 只要放行任意一项，ORDER BY 就成了注入面。
	orderColumnRegex = regexp.MustCompile("^`?[a-zA-Z0-9_]+`?(?:\\.`?[a-zA-Z0-9_]+`?)?$")

	// 列名校验结果缓存。模板里 order 是写死的常量（如 "id desc"），每次渲染都
	// 重新跑一遍正则是纯浪费；ParseOrderBy 在详情页里占 1% 以上的 CPU。
	// 键是调用方传入的列名原文，集合很小；给个上限防止异常请求把内存顶起来。
	orderColumnCacheMu sync.RWMutex
	orderColumnCache   = make(map[string]bool, 64)
)

const orderColumnCacheLimit = 1024

// isValidOrderColumn 是 orderColumnRegex 的带缓存版本，判定结果与正则完全一致。
func isValidOrderColumn(column string) bool {
	orderColumnCacheMu.RLock()
	ok, hit := orderColumnCache[column]
	orderColumnCacheMu.RUnlock()
	if hit {
		return ok
	}
	ok = orderColumnRegex.MatchString(column)
	orderColumnCacheMu.Lock()
	if len(orderColumnCache) < orderColumnCacheLimit {
		orderColumnCache[column] = ok
	}
	orderColumnCacheMu.Unlock()
	return ok
}

// isValidOrderDir 只放行 asc/desc（大小写不敏感），与 orderDirRegex 等价。
// 这里直接比字符串：两种情况穷举即可，没必要为正则付编译机开销。
func isValidOrderDir(dir string) bool {
	return strings.EqualFold(dir, "asc") || strings.EqualFold(dir, "desc")
}

func ParseOrderBy(order string, prefix string) string {
	if order == "" {
		return ""
	}
	if prefix != "" && strings.HasSuffix(prefix, ".") {
		prefix = prefix[:len(prefix)-1]
	}

	orders := strings.Split(order, ",")
	validOrders := make([]string, 0, len(orders))

	for _, o := range orders {
		fields := strings.Fields(o)
		switch len(fields) {
		case 0:
			continue
		case 1, 2:
		default:
			continue
		}

		column := fields[0]
		if isRandomOrder(column) {
			// RAND() 是唯一放行的表达式，附方向词视为无效排序
			if len(fields) == 1 {
				validOrders = append(validOrders, "RAND()")
			}
			continue
		}
		if !isValidOrderColumn(column) {
			continue
		}

		dir := ""
		if len(fields) == 2 {
			if !isValidOrderDir(fields[1]) {
				continue
			}
			dir = " " + fields[1]
		}

		if prefix != "" && !strings.Contains(column, ".") {
			column = prefix + "." + column
		}
		validOrders = append(validOrders, column+dir)
	}

	return strings.Join(validOrders, ", ")
}

func isRandomOrder(field string) bool {
	switch strings.ToLower(field) {
	case "rand", "rand()", "random", "random()":
		return true
	}
	return false
}

func (w *Website) ApiGetSystemSetting() *config.SystemConfig {
	setting := *w.System
	if !strings.HasPrefix(setting.SiteLogo, "http") {
		setting.SiteLogo = w.PluginStorage.StorageUrl + "/" + strings.TrimPrefix(w.System.SiteLogo, "/")
	}
	return &setting
}

func (w *Website) ApiGetContactSetting() *config.ContactConfig {
	setting := *w.Contact
	if !strings.HasPrefix(setting.Qrcode, "http") {
		setting.Qrcode = w.PluginStorage.StorageUrl + "/" + strings.TrimPrefix(setting.Qrcode, "/")
	}

	return &setting
}

func (w *Website) ApiGetIndexSetting() *config.IndexConfig {
	setting := *w.Index

	return &setting
}

func (w *Website) ApiGetDiyFields(render bool) []config.CustomField {
	fields := w.GetDiyFieldSetting()

	frontUrl := w.System.BaseUrl
	if w.System.FrontUrl != "" {
		frontUrl = w.System.FrontUrl
	}
	var newFields = make([]config.CustomField, 0, len(fields))
	for _, field := range fields {
		if (field.Value == nil || field.Value == "" || field.Value == 0) &&
			field.Type != config.CustomFieldTypeRadio &&
			field.Type != config.CustomFieldTypeCheckbox &&
			field.Type != config.CustomFieldTypeSelect {
			// default
			field.Value = field.Content
		}
		if (field.Type == config.CustomFieldTypeImage || field.Type == config.CustomFieldTypeFile || field.Type == config.CustomFieldTypeEditor) &&
			field.Value != nil {
			value, ok2 := field.Value.(string)
			if ok2 {
				if field.Type == config.CustomFieldTypeEditor && render {
					value = library.MarkdownToHTML(value, frontUrl, w.Content.FilterOutlink)
				}
				field.Value = w.ReplaceContentUrl(value, true)
			}
		} else if field.Type == config.CustomFieldTypeImages && field.Value != nil {
			if val, ok := field.Value.([]interface{}); ok {
				for j, v2 := range val {
					v2s, _ := v2.(string)
					val[j] = w.ReplaceContentUrl(v2s, true)
				}
				field.Value = val
			}
		} else if field.Type == config.CustomFieldTypeTexts && field.Value != nil {
			field.Value = w.FormatCustomFieldTexts(field.Value, true)
		} else if field.Type == config.CustomFieldTypeTimeline && field.Value != nil {
			var val config.TimelineField
			_ = json.Unmarshal([]byte(fmt.Sprint(field.Value)), &val)
			field.Value = val
		} else if field.Type == config.CustomFieldTypeArchive && field.Value != nil {
			// 列表
			var arcIds []int64
			buf, _ := json.Marshal(field.Value)
			_ = json.Unmarshal(buf, &arcIds)
			if len(arcIds) == 0 && field.Content != "" {
				value, _ := strconv.ParseInt(fmt.Sprint(field.Content), 10, 64)
				if value > 0 {
					arcIds = append(arcIds, value)
				}
			}
			if len(arcIds) > 0 {
				archives, _, _ := w.GetArchiveList(func(tx *gorm.DB) *gorm.DB {
					return tx.Where(dialect.Q(tx, "archives.`id` IN (?)"), arcIds)
				}, "archives.id ASC", 0, len(arcIds))
				field.Value = archives
			} else {
				field.Value = nil
			}
		} else if field.Type == config.CustomFieldTypeCategory {
			value, err := strconv.ParseInt(fmt.Sprint(field.Value), 10, 64)
			if err != nil && field.Content != "" {
				value, _ = strconv.ParseInt(fmt.Sprint(field.Content), 10, 64)
			}
			if value > 0 {
				// 共享缓存里的指针不能就地改：拷贝一份再补 Link
				// （GetCacheCategoriesByIds 里也是这么做的，见那里的注释）
				category := CloneCategory(w.GetCategoryFromCache(uint(value)))
				if category != nil {
					if category.Link == "" {
						category.Link = w.GetUrl("category", category, 0)
					}
					field.Value = category
				} else {
					field.Value = nil
				}
			} else {
				field.Value = nil
			}
		}

		newFields = append(newFields, field)
	}

	return fields
}

func (w *Website) ApiGetGuestbookFields() []*config.CustomField {
	fields := w.GetGuestbookFields()
	for i := range fields {
		//分割items
		fields[i].SplitContent()
	}

	return fields
}

func (w *Website) ApiGetBanners(bannerType string) ([]*config.BannerItem, error) {
	var bannerList = make([]*config.BannerItem, 0, 10)
	for _, tmpList := range w.Banner.Banners {
		if tmpList.Type == bannerType {
			for _, banner := range tmpList.List {
				if !strings.HasPrefix(banner.Logo, "http") && !strings.HasPrefix(banner.Logo, "//") {
					banner.Logo = w.PluginStorage.StorageUrl + "/" + strings.TrimPrefix(banner.Logo, "/")
				}
				bannerList = append(bannerList, &banner)
			}
		}
	}

	return bannerList, nil
}

func (w *Website) ApiGetLanguages() ([]config.MultiLangSite, error) {
	// 获取当前的链接
	mainId := w.ParentId
	if mainId == 0 {
		mainId = w.Id
	}

	mainSite := GetWebsite(mainId)
	if mainSite.MultiLanguage.Open == false {
		return nil, nil
	}

	languages := w.GetMultiLangSites(mainId, false)

	return languages, nil
}

func (w *Website) GetArchiveOptionsFilter() []response.FilterGroup {
	var filterGroups []response.FilterGroup
	cacheKey := "archive-options-filter"
	err := w.Cache.Get(cacheKey, &filterGroups)
	if err != nil {

		var skuOptions []*model.ArchiveOption
		w.DB.Model(model.ArchiveOption{}).Joins("INNER JOIN archives on archives.id = archive_options.archive_id").Find(&skuOptions)
		var skuTitles = map[string][]int64{}
		for _, v := range skuOptions {
			v.Title = strings.Title(v.Title)
			if len(v.Title) == 0 {
				continue
			}
			skuTitles[v.Title] = append(skuTitles[v.Title], v.Id)
		}
		// 获取optionValue
		var skuValues = map[string][]model.ArchiveOptionValue{}
		for k, v := range skuTitles {
			if len(v) > 0 {
				var valueTitles []model.ArchiveOptionValue
				valueQuery := w.DB.Model(model.ArchiveOptionValue{}).Where("option_id IN (?)", v)
				if dialect.Of(w.DB).Kind() == dialect.Postgres {
					// PostgreSQL 严格要求非聚合列出现在 GROUP BY 中；GROUP BY title 却
					// SELECT 全部列会直接报 42803。DISTINCT ON (title) 保持「每个标题
					// 取一行」的语义，MySQL 路径仍走原来的 GROUP BY（R1）。
					valueQuery = valueQuery.Select("DISTINCT ON (title) *").Order("title, id")
				} else {
					valueQuery = valueQuery.Group("title")
				}
				valueQuery.Find(&valueTitles)
				if len(valueTitles) == 0 {
					continue
				}
				skuValues[k] = valueTitles
			}
		}
		// map 按 key 排序
		var sortKeys []string
		for k := range skuValues {
			sortKeys = append(sortKeys, k)
		}
		sort.Strings(sortKeys)

		for _, k := range sortKeys {
			filterGroup := response.FilterGroup{
				Name:      k,
				FieldName: "filter.option." + k,
			}
			for _, v := range skuValues[k] {
				filterGroup.Items = append(filterGroup.Items, response.FilterItem{
					Label: v.Title,
					Value: v.Title,
					Link:  v.Title,
					Color: v.Color,
				})
			}
			filterGroups = append(filterGroups, filterGroup)
		}

		w.Cache.Set(cacheKey, filterGroups, 1800)
	}

	return filterGroups
}

func (w *Website) GetMetadata(params map[string]string) *response.WebInfo {
	var err error
	var currentPage = 1
	if params["page"] != "" {
		currentPage, err = strconv.Atoi(params["page"])
		if err != nil {
			currentPage = 1
		}
	}
	webInfo := &response.WebInfo{
		StatusCode: 200,
		Params:     params,
	}

	switch params["match"] {
	case "notfound":
		// 走到 not Found
		webInfo.StatusCode = 404
		webInfo.Title = "404 Not Found"
		break
	case PatternArchive:
		id, _ := strconv.ParseInt(params["id"], 10, 64)
		urlToken := params["filename"]
		var archive *model.Archive
		var err error
		if urlToken != "" {
			//优先使用urlToken
			archive, err = w.GetArchiveByUrlToken(urlToken)
		} else {
			archive, err = w.GetArchiveById(id)
		}
		if err != nil {
			webInfo.StatusCode = 404
			webInfo.Title = "404 Not Found"
			break
		}
		archive.GetThumb(w.PluginStorage.StorageUrl, w.Content.DefaultThumb)
		webInfo.Title = archive.Title
		if archive.SeoTitle != "" {
			webInfo.Title = archive.SeoTitle
		}
		webInfo.Keywords = archive.Keywords
		webInfo.Description = archive.Description
		webInfo.NavBar = int64(archive.CategoryId)
		webInfo.PageId = archive.Id
		webInfo.ModuleId = int64(archive.ModuleId)
		webInfo.Image = archive.Logo
		//设置页面名称，方便tags识别
		webInfo.PageName = "archiveDetail"
		webInfo.CanonicalUrl = archive.CanonicalUrl
		if webInfo.CanonicalUrl == "" {
			webInfo.CanonicalUrl = w.GetUrl("archive", archive, 0)
		}
		break
	case PatternArchiveIndex:
		urlToken := params["module"]
		module := w.GetModuleFromCacheByToken(urlToken)
		if module == nil {
			webInfo.StatusCode = 404
			webInfo.Title = "404 Not Found"
			break
		}
		webInfo.Title = module.Title
		webInfo.Keywords = module.Keywords
		webInfo.Description = module.Description

		//设置页面名称，方便tags识别
		webInfo.CurrentPage = currentPage
		webInfo.PageName = "archiveIndex"
		webInfo.NavBar = int64(module.Id)
		webInfo.PageId = int64(module.Id)
		webInfo.ModuleId = int64(module.Id)
		webInfo.CanonicalUrl = w.GetUrl("archiveIndex", module, 0)
		break
	case PatternCategory:
		categoryId, _ := strconv.ParseInt(params["id"], 10, 64)
		catId, _ := strconv.ParseInt(params["catid"], 10, 64)
		if catId > 0 {
			categoryId = catId
		}
		var category *model.Category
		urlToken := params["filename"]
		multiCatNames := params["multicatname"]
		if multiCatNames != "" {
			chunkCatNames := strings.Split(multiCatNames, "/")
			urlToken = chunkCatNames[len(chunkCatNames)-1]
			isErr := false
			for _, catName := range chunkCatNames {
				tmpCat := w.GetCategoryFromCacheByToken(catName, category)
				if tmpCat == nil || (category != nil && tmpCat.ParentId != category.Id) {
					isErr = true
					break
				}
				category = tmpCat
			}
			if isErr {
				webInfo.StatusCode = 404
				webInfo.Title = "404 Not Found"
				break
			}
		} else {
			if urlToken != "" {
				//优先使用urlToken
				category = w.GetCategoryFromCacheByToken(urlToken)
			} else {
				category = w.GetCategoryFromCache(uint(categoryId))
			}
		}
		if category == nil || category.Status != config.ContentStatusOK {
			webInfo.StatusCode = 404
			webInfo.Title = "404 Not Found"
			break
		}
		category.GetThumb(w.PluginStorage.StorageUrl, w.Content.DefaultThumb)
		webInfo.Title = category.Title
		if category.SeoTitle != "" {
			webInfo.Title = category.SeoTitle
		}
		webInfo.CurrentPage = currentPage
		webInfo.Keywords = category.Keywords
		webInfo.Description = category.Description
		webInfo.NavBar = int64(category.Id)
		webInfo.PageId = int64(category.Id)
		webInfo.ModuleId = int64(category.ModuleId)
		webInfo.PageName = "archiveList"
		webInfo.CanonicalUrl = w.GetUrl("category", category, currentPage)
		break
	case PatternPage:
		categoryId, _ := strconv.ParseInt(params["id"], 10, 64)
		catId, _ := strconv.ParseInt(params["catid"], 10, 64)
		if catId > 0 {
			categoryId = catId
		}
		urlToken := params["filename"]
		var category *model.Category
		if urlToken != "" {
			//优先使用urlToken
			category = w.GetCategoryFromCacheByToken(urlToken)
		} else {
			category = w.GetCategoryFromCache(uint(categoryId))
		}
		if category == nil || category.Status != config.ContentStatusOK {
			webInfo.StatusCode = 404
			webInfo.Title = "404 Not Found"
			break
		}

		//修正，如果这里读到的的category，则跳到category中
		if category.Type != config.CategoryTypePage {
			webInfo.StatusCode = 301
			webInfo.Title = "301 Redirect"
			webInfo.CanonicalUrl = w.GetUrl("category", category, 0)
			break
		}
		category.GetThumb(w.PluginStorage.StorageUrl, w.Content.DefaultThumb)
		webInfo.Title = category.Title
		if category.SeoTitle != "" {
			webInfo.Title = category.SeoTitle
		}
		webInfo.Keywords = category.Keywords
		webInfo.Description = category.Description
		webInfo.NavBar = int64(category.Id)
		webInfo.PageId = int64(category.Id)
		webInfo.PageName = "pageDetail"
		webInfo.CanonicalUrl = w.GetUrl("page", category, 0)
		break
	case PatternSearch:
		q := strings.TrimSpace(params["q"])
		moduleToken := params["module"]
		var module *model.Module
		if len(moduleToken) > 0 {
			module = w.GetModuleFromCacheByToken(moduleToken)
		}

		webInfo.Title = w.TplTr("Search%s", "")
		if module != nil {
			webInfo.Title = module.Title + webInfo.Title
			webInfo.ModuleId = int64(module.Id)
		}
		webInfo.CurrentPage = currentPage
		webInfo.PageName = "search"
		webInfo.CanonicalUrl = w.GetUrl(fmt.Sprintf("/search?q=%s(&page={page})", url.QueryEscape(q)), nil, currentPage)
		break
	case PatternTagIndex:
		webInfo.Title = w.TplTr("TagList")
		webInfo.CurrentPage = currentPage
		webInfo.PageName = "tagIndex"
		webInfo.CanonicalUrl = w.GetUrl("tagIndex", nil, currentPage)
		break
	case PatternTag:
		tagId, _ := strconv.ParseInt(params["id"], 10, 64)
		urlToken := params["filename"]
		var tag *model.Tag
		var err error
		if urlToken != "" {
			//优先使用urlToken
			tag, err = w.GetTagByUrlToken(urlToken)
		} else {
			tag, err = w.GetTagById(uint(tagId))
		}
		if err != nil {
			webInfo.StatusCode = 404
			webInfo.Title = "404 Not Found"
			break
		}
		tag.GetThumb(w.PluginStorage.StorageUrl, w.Content.DefaultThumb)
		webInfo.Title = tag.Title
		if tag.SeoTitle != "" {
			webInfo.Title = tag.SeoTitle
		}
		webInfo.CurrentPage = currentPage
		webInfo.Keywords = tag.Keywords
		webInfo.Description = tag.Description
		webInfo.NavBar = int64(tag.Id)
		webInfo.PageId = int64(tag.Id)
		webInfo.PageName = "tag"
		webInfo.CanonicalUrl = w.GetUrl("tag", tag, currentPage)
		break
	case "index":
		webTitle := w.Index.SeoTitle
		webInfo.Title = webTitle
		webInfo.Keywords = w.Index.SeoKeywords
		webInfo.Description = w.Index.SeoDescription
		webInfo.Image = w.System.SiteLogo
		//设置页面名称，方便tags识别
		webInfo.CurrentPage = currentPage
		webInfo.PageName = "index"
		webInfo.CanonicalUrl = w.GetUrl("", nil, 0)
		break
	case PatternPeople:
		id, _ := strconv.ParseInt(params["id"], 10, 64)
		urlToken := params["filename"]
		var user *model.User
		var err error
		if urlToken != "" {
			//优先使用urlToken
			user, err = w.GetUserInfoByUrlToken(urlToken)
		} else {
			user, err = w.GetUserInfoById(uint(id))
		}
		if err != nil {
			webInfo.StatusCode = 404
			webInfo.Title = "404 Not Found"
			break
		}

		webInfo.Title = user.UserName
		webInfo.NavBar = int64(user.Id)
		webInfo.PageId = int64(user.Id)
		webInfo.PageName = "userDetail"
		webInfo.CanonicalUrl = w.GetUrl(PatternPeople, user, 0)
		break
	}

	return webInfo
}
