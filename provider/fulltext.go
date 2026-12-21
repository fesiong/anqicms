package provider

import (
	"errors"
	"fmt"
	"kandaoni.com/anqicms/library/dialect"
	"log"

	"gorm.io/gorm"
	"kandaoni.com/anqicms/library"
	"kandaoni.com/anqicms/model"
	"kandaoni.com/anqicms/provider/fulltext"
)

const (
	InitSqlLimit = 100
)

type FulltextStatus struct {
	Status  int    `json:"status"`  // 0 未启用，1初始化中，2 初始化完成，-1 错误
	Total   int64  `json:"total"`   // 索引总数
	Current int64  `json:"current"` // 当前进度
	Indexed int64  `json:"indexed"` // 索引中的文档数量（由搜索引擎统计）
	Msg     string `json:"msg"`     // 进度消息
}

// GetFullTextStatus 返回状态快照。
// Indexed 每次调用都向搜索引擎取一次实时值（悟空读的是内存计数器，开销可忽略），
// 因此不需要额外缓存；返回副本是为了避免与后台构建协程同时读写同一个结构体。
func (w *Website) GetFullTextStatus() *FulltextStatus {
	if w.fulltextStatus == nil {
		return nil
	}
	status := *w.fulltextStatus
	if w.searcher != nil {
		if n, err := w.searcher.Count(); err == nil {
			status.Indexed = n
		}
	}
	return &status
}

func (w *Website) InitFulltext(focus bool) {
	if w.PluginFulltext == nil || !w.PluginFulltext.Open || len(w.PluginFulltext.Modules) == 0 || w.searcher != nil {
		return
	}
	w.fulltextStatus = &FulltextStatus{
		Status: 1,
		Msg:    "Initializing",
	}
	var err error

	log.Println("fulltext init")
	// 使用数据库名称作为indexName
	indexName := w.Mysql.Database
	if w.PluginFulltext.Engine == "zincsearch" {
		// zinc
		w.searcher, err = fulltext.NewZincSearchService(w.PluginFulltext, indexName)
	} else if w.PluginFulltext.Engine == "meilisearch" {
		// meili
		w.searcher, err = fulltext.NewMeiliSearchService(w.PluginFulltext, indexName)
	} else if w.PluginFulltext.Engine == "elasticsearch" {
		w.searcher, err = fulltext.NewElasticSearchService(w.PluginFulltext, indexName)
	} else {
		// 默认使用 wukong
		w.searcher, err = fulltext.NewWukongService(w.PluginFulltext, indexName)
		w.PluginFulltext.Initialed = false
	}
	//由于指针的原因，因此需要将它赋值给原始对象
	w2 := websites.MustGet(w.Id)
	w2.PluginFulltext = w.PluginFulltext
	w2.searcher = w.searcher
	log.Println("fulltext init", err)
	if err != nil {
		w.fulltextStatus.Status = -1
		w.fulltextStatus.Msg = "error:" + err.Error()
		log.Print("init fulltext error", err)
		return
	}
	if focus || w.PluginFulltext.Initialed == false {
		// index
		w.searcher.Index(nil)

		w.fulltextStatus.Total = w.GetExplainCount(w.DB.ToSQL(func(tx *gorm.DB) *gorm.DB {
			return tx.Model(&model.Archive{}).Where(dialect.Q(tx, "`module_id` IN(?)"), w.PluginFulltext.Modules).Find(&[]*model.Archive{})
		}))
		w.fulltextStatus.Current = 0
		var archiveCount int64
		// 导入索引：仅导入标题/关键词/描述和内容
		var lastId int64 = 0
		for {
			var archives = make([]fulltext.TinyArchive, 0, InitSqlLimit)
			if w.PluginFulltext.UseContent {
				w.DB.Table(dialect.Q(w.DB, "`archives` as archives")).Joins(dialect.Q(w.DB, "left join `archive_data` as d on archives.id=d.id")).Select(dialect.Q(w.DB, "archives.id,archives.title,archives.keywords,archives.description,archives.module_id,archives.category_id,d.content,'archive' as `type`")).Where(dialect.Q(w.DB, "archives.`id` > ? and archives.`module_id` IN(?)"), lastId, w.PluginFulltext.Modules).Order("archives.id asc").Limit(InitSqlLimit).Scan(&archives)
			} else {
				w.DB.Table(dialect.Q(w.DB, "`archives` as archives")).Select(dialect.Q(w.DB, "archives.id,archives.title,archives.keywords,archives.description,archives.module_id,archives.category_id,'archive' as `type`")).Where(dialect.Q(w.DB, "archives.`id` > ? and archives.`module_id` IN(?)"), lastId, w.PluginFulltext.Modules).Order("archives.id asc").Limit(InitSqlLimit).Scan(&archives)
			}
			if len(archives) == 0 {
				break
			}
			archiveCount += int64(len(archives))
			lastId = archives[len(archives)-1].Id
			w.fulltextStatus.Msg = fmt.Sprintf("Archive id: %d, Progress: %d/%d", archives[0].Id, archiveCount, w.fulltextStatus.Total)
			w.BulkFulltextIndex(archives)
			w.fulltextStatus.Current = archiveCount
		}
		// 导入分类
		if w.PluginFulltext.UseCategory {
			w.fulltextStatus.Total += w.GetExplainCount(w.DB.ToSQL(func(tx *gorm.DB) *gorm.DB {
				return tx.Model(&model.Category{}).Where(dialect.Q(tx, "`module_id` IN(?)"), w.PluginFulltext.Modules).Find(&[]*model.Category{})
			}))
			lastId = 0
			for {
				var categories = make([]fulltext.TinyArchive, 0, InitSqlLimit)
				if w.PluginFulltext.UseContent {
					w.DB.Model(&model.Category{}).Select(dialect.Q(w.DB, "id,title,keywords,description,module_id,content,'category' as `type`")).Where(dialect.Q(w.DB, "`id` > ? and `module_id` IN(?)"), lastId, w.PluginFulltext.Modules).Order("id asc").Limit(InitSqlLimit).Scan(&categories)
				} else {
					w.DB.Model(&model.Category{}).Select(dialect.Q(w.DB, "id,title,keywords,description,module_id,'category' as `type`")).Where(dialect.Q(w.DB, "`id` > ? and `module_id` IN(?)"), lastId, w.PluginFulltext.Modules).Order("id asc").Limit(InitSqlLimit).Scan(&categories)
				}
				if len(categories) == 0 {
					break
				}
				archiveCount += int64(len(categories))
				lastId = categories[len(categories)-1].Id
				w.fulltextStatus.Msg = fmt.Sprintf("Category id: %d, Progress: %d/%d", categories[0].Id, archiveCount, w.fulltextStatus.Total)
				w.BulkFulltextIndex(categories)
				w.fulltextStatus.Current = archiveCount
			}
		}
		// 导入标签
		if w.PluginFulltext.UseTag {
			w.fulltextStatus.Total += w.GetExplainCount(w.DB.ToSQL(func(tx *gorm.DB) *gorm.DB {
				return tx.Model(&model.Tag{}).Find(&[]*model.Tag{})
			}))
			lastId = 0
			for {
				var tags = make([]fulltext.TinyArchive, 0, InitSqlLimit)
				w.DB.Model(&model.Tag{}).Select(dialect.Q(w.DB, "id,title,keywords,description,'tag' as `type`")).Where(dialect.Q(w.DB, "`id` > ?"), lastId).Order("id asc").Limit(InitSqlLimit).Scan(&tags)
				if len(tags) == 0 {
					break
				}
				archiveCount += int64(len(tags))
				lastId = tags[len(tags)-1].Id
				w.fulltextStatus.Msg = fmt.Sprintf("Tag id: %d, Progress: %d/%d", tags[0].Id, archiveCount, w.fulltextStatus.Total)
				w.BulkFulltextIndex(tags)
				w.fulltextStatus.Current = archiveCount
			}
		}
		// 等待索引刷新完毕
		w.searcher.Flush()
		w.fulltextStatus.Status = 2
		w.fulltextStatus.Msg = "Initialized"

		w.PluginFulltext.Initialed = true
		_ = w.SaveSettingValue(FulltextSettingKey, w.PluginFulltext)

		log.Print("索引总数", archiveCount)
	} else {
		w.fulltextStatus.Status = 2
	}
}

func (w *Website) CloseFulltext() {
	// 防止出错
	w2 := GetWebsite(w.Id)
	w2.fulltextStatus = &FulltextStatus{}
	if w2.searcher == nil {
		return
	}
	w2.searcher.Close()
	w2.searcher = nil
}

func (w *Website) FlushIndex() {
	if w.searcher != nil {
		w.searcher.Flush()
	}
}

func (w *Website) AddFulltextIndex(doc fulltext.TinyArchive) {
	if w.searcher == nil {
		return
	}
	if doc.Type == fulltext.CategoryType && w.PluginFulltext.UseCategory == false {
		return
	}
	if doc.Type == fulltext.TagType && w.PluginFulltext.UseTag == false {
		return
	}
	if doc.ModuleId > 0 {
		// 跳过未勾选的模型
		exist := false
		for _, mid := range w.PluginFulltext.Modules {
			if mid == doc.ModuleId {
				exist = true
				break
			}
		}
		if !exist {
			return
		}
	}
	if w.PluginFulltext.UseContent && doc.Content != "" {
		// 内容搜索的时候，需要去除html标签
		doc.Content = library.StripTags(doc.Content)
	} else if w.PluginFulltext.UseContent == false {
		// 移除
		doc.Content = ""
	}
	_ = w.searcher.Create(doc)
}

func (w *Website) UpdateFulltextIndex(doc fulltext.TinyArchive) {
	if w.searcher == nil {
		return
	}
	if w.PluginFulltext.UseContent && doc.Content != "" {
		// 内容搜索的时候，需要去除html标签
		doc.Content = library.StripTags(doc.Content)
	} else if w.PluginFulltext.UseContent == false {
		// 移除
		doc.Content = ""
	}
	_ = w.searcher.Update(doc)
}

func (w *Website) BulkFulltextIndex(docs []fulltext.TinyArchive) {
	if w.searcher == nil {
		return
	}
	for i, doc := range docs {
		docs[i].Content = library.StripTags(doc.Content)
	}
	_ = w.searcher.Bulk(docs)
}

func (w *Website) RemoveFulltextIndex(doc fulltext.TinyArchive) {
	if w.searcher == nil {
		return
	}
	_ = w.searcher.Delete(doc)
}

func (w *Website) Search(key string, moduleId uint, page, pageSize int) (docs []fulltext.TinyArchive, total int64, err error) {
	if w.searcher == nil {
		err = errors.New(w.Tr("Uninitialized"))
		return
	}
	if moduleId > 0 && len(w.PluginFulltext.Modules) > 0 {
		var exist bool
		for _, mid := range w.PluginFulltext.Modules {
			if mid == moduleId {
				exist = true
				break
			}
		}
		if !exist {
			err = errors.New(w.Tr("Module not found"))
			return
		}
	}

	docs, total, err = w.searcher.Search(key, moduleId, page, pageSize)
	if err != nil {
		return
	}

	return
}
