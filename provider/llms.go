package provider

import (
	"bytes"
	"fmt"
	"kandaoni.com/anqicms/library/dialect"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"gorm.io/gorm"
	"kandaoni.com/anqicms/library"
	"kandaoni.com/anqicms/model"
)

// llmsTxtBudgetBytes 是 llms.txt 的体积上限。
//
// 依据 Q/SWKJ 001—2026《生成式引擎优化（GEO）企业网站建设规范》G-11「机器导读文件」：
// 「体积宜不超过 10 KB」；且 G-11 属 G-01/G-03/G-06/G-11 四项否决项之一。
// 超限部分模型侧读不到，等于没写，所以按行边界裁掉并在尾部留提示。
const llmsTxtBudgetBytes = 10 * 1024

// llmsTxtTruncatedMarker 是裁剪后的收尾提示。预算先扣掉它的长度，
// 保证「正文 + 提示」整体仍不越界。
const llmsTxtTruncatedMarker = "\n> 索引已达 10KB 上限，其余条目省略；完整内容见 llms-full.txt\n"

// atomicFile 先写同目录临时文件，成功后 rename 覆盖目标。
//
// 原实现直接 os.Create(目标)：中途 return 或进程崩溃会把线上 llms.txt 截成半截，
// 而这是对外公开文件，半截状态会一直留到下一次构建才被修好。
type atomicFile struct {
	file *os.File
	path string
	tmp  string
}

func createAtomicFile(path string) (*atomicFile, error) {
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".tmp-")
	if err != nil {
		return nil, err
	}
	// CreateTemp 固定 0600。llms.txt 由 Web 服务器直接对外提供，
	// 不改权限会出现「本机能读、线上 403」。
	if err := tmp.Chmod(0o644); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmp.Name())
		return nil, err
	}
	return &atomicFile{file: tmp, path: path, tmp: tmp.Name()}, nil
}

func (a *atomicFile) WriteString(s string) (int, error) {
	return a.file.WriteString(s)
}

// Commit 落盘并替换目标文件；失败时目标文件保持原样。
func (a *atomicFile) Commit() error {
	if err := a.file.Sync(); err != nil {
		return err
	}
	if err := a.file.Close(); err != nil {
		return err
	}
	return os.Rename(a.tmp, a.path)
}

// Discard 放弃写入并删除临时文件。Commit 成功之后不要再调用。
func (a *atomicFile) Discard() {
	_ = a.file.Close()
	_ = os.Remove(a.tmp)
}

func writeFileAtomic(path string, data []byte) error {
	f, err := createAtomicFile(path)
	if err != nil {
		return err
	}
	if _, err := f.WriteString(string(data)); err != nil {
		f.Discard()
		return err
	}
	if err := f.Commit(); err != nil {
		f.Discard()
		return err
	}
	return nil
}

// llmsTrimToBudget 把 llms.txt 正文裁到预算内：只在整行边界切（切点必为 ASCII 换行，
// 不会截断多字节字符），收尾提示整体保留。返回裁剪后的内容与被省略的字节数。
func llmsTrimToBudget(content string, budget int) (string, int) {
	return llmsTrimToBudgetWithMarker(content, budget, llmsTxtTruncatedMarker)
}

// llmsTrimToBudgetWithMarker 是 llmsTrimToBudget 的可复用实现，收尾提示可自定义。
//
// 为什么要有这个变体：主站的提示语指向 llms-full.txt（那个文件真的存在），
// 分站 llms.txt 没有 full 文件，硬套主站的提示会让模型去抓一个 404 ——
// 比不写提示更糟（模型会以为站点坏了）。所以分站传自己的提示语。
//
// 裁剪规则与主站完全一致：整行切、提示整体保留、返回被省略的字节数。
func llmsTrimToBudgetWithMarker(content string, budget int, marker string) (string, int) {
	if len(content) <= budget {
		return content, 0
	}
	keep := budget - len(marker)
	if keep < 0 {
		keep = 0
	}
	cut := content[:keep]
	if i := strings.LastIndexByte(cut, '\n'); i >= 0 {
		cut = cut[:i+1]
	} else {
		cut = ""
	}
	cut = llmsTrimDanglingHeadings(cut)
	return cut + marker, len(content) - len(cut)
}

// llmsTrimDanglingHeadings 去掉尾部空行与没有条目的分组标题，
// 避免裁剪后留下一行孤零零的 "## 分类名"。
func llmsTrimDanglingHeadings(s string) string {
	lines := strings.Split(s, "\n")
	for len(lines) > 0 {
		last := lines[len(lines)-1]
		if last == "" || strings.HasPrefix(last, "## ") {
			lines = lines[:len(lines)-1]
			continue
		}
		break
	}
	if len(lines) == 0 {
		return ""
	}
	return strings.Join(lines, "\n") + "\n"
}

type LLMsBuildStatus struct {
	Status  int    `json:"status"`  // 0 = 未开始，1 = 进行中，2 = 已完成，-1 = 失败
	Percent int    `json:"percent"` // 进度百分比
	Current int64  `json:"current"` // 当前进度数量
	Total   int64  `json:"total"`   // 总进度数量
	Msg     string `json:"msg"`     // 失败原因（status = -1 时有效）

	// 进度字段由后台构建协程写、status 端点按秒读，必须加锁；
	// 对外只给 snapshot() 的副本，别把本结构体直接交给 JSON 编码。
	mu         sync.Mutex
	delayTimer *time.Timer
}

// snapshot 返回进度副本（不带锁与计时器）。手动构造字面量而不是 `*s`，
// 因为复制一个带 sync.Mutex 的结构体会被 go vet 的 copylocks 拦下。
func (s *LLMsBuildStatus) snapshot() *LLMsBuildStatus {
	s.mu.Lock()
	defer s.mu.Unlock()
	return &LLMsBuildStatus{
		Status:  s.Status,
		Percent: s.Percent,
		Current: s.Current,
		Total:   s.Total,
		Msg:     s.Msg,
	}
}

// begin 标记"开始构建"；已有构建在跑时返回 false，调用方应直接返回，不要覆盖别人的进度。
func (s *LLMsBuildStatus) begin() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.Status == 1 {
		return false
	}
	s.Status = 1
	s.Percent = 0
	s.Current = 0
	s.Total = 0
	s.Msg = ""
	return true
}

func (s *LLMsBuildStatus) isBuilding() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.Status == 1
}

func (s *LLMsBuildStatus) setTotal(total int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.Total = total
}

// step 推进一格，返回推进后的 Current。Total 为 0 时不动百分比（避免除零）。
func (s *LLMsBuildStatus) step() int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.Current++
	if s.Total > 0 {
		percent := int(float64(s.Current) / float64(s.Total) * 100)
		if percent > 100 {
			percent = 100
		}
		s.Percent = percent
	}
	return s.Current
}

func (s *LLMsBuildStatus) finish() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.Status = 2
	s.Percent = 100
	s.delayTimer = nil
}

func (s *LLMsBuildStatus) fail(err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.Status = -1
	if err != nil {
		s.Msg = err.Error()
	}
}

// setDelayTimer 换掉上一个延时任务（先停旧的，避免一次保存触发多次构建）。
func (s *LLMsBuildStatus) setDelayTimer(t *time.Timer) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.delayTimer != nil {
		s.delayTimer.Stop()
	}
	s.delayTimer = t
}

// llmsBuildStatuses 按站点 id 保存构建状态（map[uint]*LLMsBuildStatus）。
//
// 为什么不挂在 Website 字段上：CurrentSite/CurrentSubSite 返回的是请求副本
// （cloneWithContext 浅拷贝），副本上给字段**重新赋指针**只改副本自身，主实例仍是 nil。
// 于是 GET /plugin/llms/status 永远读到 nil —— 前端把 {finished,building} 当进度对象
// 渲染出 "undefined / undefined (undefined%)"（2026-11-19 实测）。包级表不经过副本，
// 天然绕开这一整类问题。
var llmsBuildStatuses sync.Map

// llmsBuildState 返回（必要时创建）站点共享的构建状态对象。
func (w *Website) llmsBuildState() *LLMsBuildStatus {
	if w == nil {
		return nil
	}
	if v, ok := llmsBuildStatuses.Load(w.Id); ok {
		return v.(*LLMsBuildStatus)
	}
	actual, _ := llmsBuildStatuses.LoadOrStore(w.Id, &LLMsBuildStatus{})
	return actual.(*LLMsBuildStatus)
}

// GetLLMsBuildStatus 返回状态快照；nil 表示本次进程内还没有任何构建记录。
func (w *Website) GetLLMsBuildStatus() *LLMsBuildStatus {
	if w == nil {
		return nil
	}
	v, ok := llmsBuildStatuses.Load(w.Id)
	if !ok {
		return nil
	}
	return v.(*LLMsBuildStatus).snapshot()
}

// ImmediateLLMsBuild 立即生成LLMs.txt，配置为0时调用
func (w *Website) ImmediateLLMsBuild() {
	// 未开启LLMs
	if w.PluginLLMs == nil || !w.PluginLLMs.Open {
		return
	}
	if w.PluginLLMs.UpdateFrequency != 0 {
		return
	}
	status := w.llmsBuildState()
	if status == nil || status.isBuilding() {
		// 正在生成中，跳过本次
		return
	}

	// 必须在这里就脱离请求上下文：计时器 30 秒后才跑，那时请求 ctx 早已 cancel，
	// 副本上的查询会直接报 context canceled，任务静默跑一半就没了。
	task := w.Async()
	// 延时30秒开始生成（并取消上一个延时任务）
	status.setDelayTimer(time.AfterFunc(time.Second*30, func() {
		if status.isBuilding() {
			// 正在生成中，跳过本次
			return
		}
		_ = task.LLMsBuild()
	}))
}

// StartLLMsBuild 异步触发构建：同步占位（status=1），耗时的写文件放到后台，
// 让前端每秒轮询 /plugin/llms/status 能看到真实进度。
// 返回 false 表示未开启或已有构建在跑（不重复启动）。
func (w *Website) StartLLMsBuild() bool {
	if w.PluginLLMs == nil || !w.PluginLLMs.Open {
		return false
	}
	status := w.llmsBuildState()
	if status == nil || !status.begin() {
		return false
	}
	task := w.Async() // 请求返回后 ctx 会被 cancel，后台任务不能挂在请求上下文上
	go func() {
		// 这是裸 goroutine，没有 iris 的 per-request recover 兜底：
		// 构建过程里任何 panic（脏数据、System/Index 为 nil）都会打挂整个进程，
		// 所以必须自己 recover，并把失败落进状态，前端才不会永远停在"进行中"。
		defer func() {
			if r := recover(); r != nil {
				status.fail(fmt.Errorf("llms build panic: %v", r))
			}
		}()
		if err := task.llmsBuildFile(status); err != nil {
			status.fail(err)
			return
		}
		status.finish()
	}()
	return true
}

// LLMsBuild 同步生成 llms.txt（定时任务、文章变更后的延时构建走这里）。
func (w *Website) LLMsBuild() error {
	// 检查LLMs配置是否开启
	if w.PluginLLMs == nil || !w.PluginLLMs.Open {
		return nil
	}
	status := w.llmsBuildState()
	if status == nil || !status.begin() {
		// 已有构建在跑，跳过本次，别把进行中的进度重置掉
		return nil
	}
	if err := w.llmsBuildFile(status); err != nil {
		status.fail(err)
		return err
	}
	status.finish()
	return nil
}

// llmsBuildJob 一条待写入的条目：页面（isPage）或某个模型下的分类。
type llmsBuildJob struct {
	category *model.Category
	moduleId uint
	isPage   bool
}

// llmsBuildJobs 按写入顺序列出待处理条目：先页面，再按模块顺序排各分类。
//
// 排除项（页面 / 模块 / 分类）只在这里过滤一次，"算总进度"和"写文件"都用这份清单，
// 避免两处各写一遍过滤条件后慢慢长歪。
func (w *Website) llmsBuildJobs() []llmsBuildJob {
	categories := w.GetCacheCategories()
	jobs := make([]llmsBuildJob, 0, len(categories))
	for _, pageCategory := range categories {
		if pageCategory.Type != 3 || llmsIdInList(w.PluginLLMs.ExcludePageIds, pageCategory.Id) {
			continue
		}
		jobs = append(jobs, llmsBuildJob{category: pageCategory, isPage: true})
	}
	for _, module := range w.GetCacheModules() {
		if llmsIdInList(w.PluginLLMs.ExcludeModuleIds, module.Id) {
			continue
		}
		for _, category := range categories {
			if category.ModuleId != module.Id || llmsIdInList(w.PluginLLMs.ExcludeCategoryIds, category.Id) {
				continue
			}
			jobs = append(jobs, llmsBuildJob{category: category, moduleId: module.Id})
		}
	}
	return jobs
}

func llmsIdInList(list []uint, id uint) bool {
	for _, item := range list {
		if item == id {
			return true
		}
	}
	return false
}

// countArchivesByCategory 一次分组查询拿到各分类的文章数，用于把进度分母算准
// （每个分类最多写 limit 篇，所以分母不能直接用全站文章数）。
func (w *Website) countArchivesByCategory() map[uint]int64 {
	counts := make(map[uint]int64)
	if w.DB == nil {
		return counts
	}
	var rows []struct {
		CategoryId uint
		Total      int64
	}
	err := w.DB.WithContext(w.Ctx()).Model(&model.Archive{}).
		Select("category_id, count(*) as total").
		Group("category_id").
		Scan(&rows).Error
	if err != nil {
		// 统计失败不影响生成，只是进度分母退化成"条目数"
		return counts
	}
	for _, row := range rows {
		counts[row.CategoryId] = row.Total
	}
	return counts
}

// llmsBuildFile 是真正的生成逻辑，进度通过 status 对外可见；
// 状态的开始/结束由调用方负责（这样同步与异步两个入口可以共用一份实现）。
func (w *Website) llmsBuildFile(status *LLMsBuildStatus) error {
	// 准备生成LLMs.txt文件
	filePath := w.PublicPath + "llms.txt"
	fullFilePath := w.PublicPath + "llms-full.txt"
	fullFileUrl := w.System.BaseUrl + "/llms-full.txt"

	// 收集需要包含的文章数据。
	//
	// 总数按"实际会写入的条数"算：原实现拿全站文章数当分母，而每个分类最多只写
	// limit 篇（还有排除项），于是进度条走到十几%就跳到 100%
	//（2026-11-19 实测 521 / 3494，写完了还显示 15%）。
	jobs := w.llmsBuildJobs()

	limit := w.PluginLLMs.MaxPostPerType
	if limit == 0 {
		limit = 100 // 不设置，则默认100
	}
	maxWords := w.PluginLLMs.MaxWords
	if maxWords == 0 {
		maxWords = 250 // 不设置，则默认250
	}

	archiveCounts := w.countArchivesByCategory()
	totalCount := int64(len(jobs))
	for _, job := range jobs {
		if job.isPage {
			continue
		}
		count := archiveCounts[job.category.Id]
		if count > int64(limit) {
			count = int64(limit)
		}
		totalCount += count
	}
	// 设置总进度
	status.setTotal(totalCount)

	// 开始生成文件。
	// llms.txt 是小文件（≤10KB），先在内存里生成，再裁剪、整份原子替换；
	// llms-full.txt 可能有几十 MB，仍流式写临时文件。
	var txt bytes.Buffer

	fullFile, err := createAtomicFile(fullFilePath)
	if err != nil {
		return err
	}
	// 只有 Commit 成功才允许临时文件留下；任何提前 return 都清掉，
	// 目标文件保持上一次的完整版本。
	committed := false
	defer func() {
		if !committed {
			fullFile.Discard()
		}
	}()

	// 写入标题
	//
	// 优先级：LLMs 插件自己的标题（显式针对索引文件的文案）→ GEO 实体名称 →
	// 站点名。GEO 实体填在中间而不是第一位：插件标题是专门写给 llms.txt 的，
	// 硬被实体名盖掉会让人以为设置没生效；但插件没填时就要用实体名，否则
	// llms.txt 与页脚/JSON-LD 的实体名对不上（G-24）。
	llmsTitle := w.PluginLLMs.LLMSTitle
	if llmsTitle == "" {
		if entity := w.GeoEntity(); entity != nil {
			llmsTitle = entity.Name
		}
	}
	if llmsTitle == "" {
		llmsTitle = w.System.SiteName
	}
	_, err = txt.WriteString("# " + llmsTitle + "\n\n")
	if err != nil {
		return err
	}

	// 写入描述
	//
	// 同理：插件描述 → 实体描述 → 首页 SEO 描述。
	llmsDescription := w.PluginLLMs.LLMSDescrption
	if llmsDescription == "" {
		if entity := w.GeoEntity(); entity != nil {
			llmsDescription = entity.Description
		}
	}
	if llmsDescription == "" {
		llmsDescription = w.Index.SeoDescription
	}
	_, err = txt.WriteString("> " + llmsDescription + "\n\n")
	if err != nil {
		return err
	}

	// 实体事实块：AI 抓取时最常问的就是「这是谁、在哪、怎么联系、有什么资质」。
	// 只在 GEO 实体启用时输出，避免给没配实体的站点凭空造事实。
	if entity := w.GeoEntity(); entity != nil {
		facts := geoLlmsFacts(entity)
		for _, line := range facts {
			if _, err = txt.WriteString(line + "\n"); err != nil {
				return err
			}
		}
		if len(facts) > 0 {
			txt.WriteString("\n")
		}
	}

	// 写入额外描述
	if w.PluginLLMs.LLMSAfterDescription != "" {
		_, err = txt.WriteString("> " + w.PluginLLMs.LLMSAfterDescription + "\n\n")
		if err != nil {
			return err
		}
	}

	// 写入 fullFilePath
	txt.WriteString("## Full Content Export\n\n")
	txt.WriteString("- **URL**: " + fullFileUrl + "\n\n")

	// 先生成 page
	txt.WriteString("## Page\n\n")
	for _, job := range jobs {
		if !job.isPage {
			continue
		}
		pageCategory := job.category
		status.step()
		// 写入页面链接
		link := w.GetUrl("page", pageCategory, 0)
		tmpData := "- [" + pageCategory.Title + "](" + link + ")"
		if pageCategory.Description != "" {
			description := library.ParseDescription(pageCategory.Description, maxWords)
			tmpData += ": " + description
		}
		_, err = txt.WriteString(tmpData + "\n")
		if err != nil {
			return err
		}
		// 写入 fullFilePath
		fullData := "---\ntitle: " + pageCategory.Title + "\n"
		if w.PluginLLMs.IncludeMetadata {
			published := time.Unix(pageCategory.CreatedTime, 0).Format("2006-01-02")
			modified := time.Unix(pageCategory.UpdatedTime, 0).Format("2006-01-02")
			fullData += "- published: " + published + "\n- modified: " + modified + "\n"
		}
		if w.PluginLLMs.IncludeDescription {
			description := library.ParseDescription(pageCategory.Description, maxWords)
			fullData += "- description: " + description + "\n"
		}
		fullData += "---\n\n"
		fullData += library.HtmlToMarkdown(pageCategory.Content)

		_, err = fullFile.WriteString(fullData + "\n\n")
		if err != nil {
			return err
		}
	}
	txt.WriteString("\n")

	// 获取所有模块（排除项已在 llmsBuildJobs 里过滤，这里只按模块分组输出）
	modules := w.GetCacheModules()
	for _, module := range modules {
		for _, job := range jobs {
			if job.isPage || job.moduleId != module.Id {
				continue
			}
			category := job.category
			status.step()
			// 写入分类链接
			txt.WriteString("## " + category.Title + "\n\n")
			link := w.GetUrl("category", category, 0)
			tmpData := "[" + category.Title + "](" + link + ")"
			if category.Description != "" {
				description := library.ParseDescription(category.Description, maxWords)
				tmpData += " " + description
			}
			_, err = txt.WriteString(tmpData + "\n\n")
			if err != nil {
				return err
			}
			// 写入该分类下的所有文章
			archives, _, _ := w.GetArchiveList(func(tx *gorm.DB) *gorm.DB {
				tx = tx.Where(dialect.Q(tx, "`module_id` = ? AND `category_id` = ?"), module.Id, category.Id)
				return tx
			}, "archives.id DESC", 0, limit, 0)
			for _, archive := range archives {
				// 只看前1000条文章的内容写入 fullFilePath（按累计条目数，与原实现一致）
				position := status.step()
				// 写入文章链接
				link := w.GetUrl("archive", archive, 0)
				tmpData := "- [" + archive.Title + "](" + link + ")"
				if archive.Description != "" {
					description := library.ParseDescription(archive.Description, maxWords)
					tmpData += ": " + description
				}
				_, err = txt.WriteString(tmpData + "\n")
				if err != nil {
					return err
				}
				if position < 1000 {
					// 写入 fullFilePath
					fullData := "---\ntitle: " + archive.Title + "\n"
					if w.PluginLLMs.IncludeMetadata {
						published := time.Unix(archive.CreatedTime, 0).Format("2006-01-02")
						modified := time.Unix(archive.UpdatedTime, 0).Format("2006-01-02")
						fullData += "- published: " + published + "\n- modified: " + modified + "\n"
					}
					if w.PluginLLMs.IncludeDescription {
						description := library.ParseDescription(archive.Description, maxWords)
						fullData += "- description: " + description + "\n"
					}
					if w.PluginLLMs.IncludeCategory {
						fullData += "- category: " + category.Title + "\n"
					}
					if w.PluginLLMs.IncludeTag {
						tags := w.GetTagsByItemId(archive.Id)
						if len(tags) > 0 {
							tagNames := make([]string, 0, len(tags))
							for _, tag := range tags {
								tagNames = append(tagNames, tag.Title)
							}
							fullData += "- tags: " + strings.Join(tagNames, ", ") + "\n"
						}
					}
					if w.PluginLLMs.IncludeExtra {
						archiveParams := w.GetArchiveExtra(archive.ModuleId, archive.Id, true)
						if len(archiveParams) > 0 {
							for _, param := range archiveParams {
								if param.Value != nil && param.Value != "" {
									fullData += "- " + param.Name + ": " + fmt.Sprint(param.Value) + "\n"
								}
							}
						}
					}
					fullData += "---\n\n"
					fullData += library.HtmlToMarkdown(archive.Content)

					_, err = fullFile.WriteString(fullData + "\n\n")
					if err != nil {
						return err
					}
				}
			}
			txt.WriteString("\n")
		}
	}

	// 写入结尾描述
	if w.PluginLLMs.LLMSEndDescription != "" {
		_, err = txt.WriteString("> " + w.PluginLLMs.LLMSEndDescription + "\n")
		if err != nil {
			return err
		}
	}

	// 按预算裁剪索引。超限时只丢尾部条目（页面在前、分类在后），
	// 并留下指向 llms-full.txt 的提示，不让文件悄悄变成半截。
	content, dropped := llmsTrimToBudget(txt.String(), llmsTxtBudgetBytes)
	if dropped > 0 {
		log.Printf("llms.txt 超出 %d 字节预算，按行边界裁掉 %d 字节；完整内容见 llms-full.txt\n",
			llmsTxtBudgetBytes, dropped)
	}

	// 先提交 full 再提交索引：索引里指向 llms-full.txt，顺序反了会出现短暂死链。
	if err := fullFile.Commit(); err != nil {
		return err
	}
	committed = true
	if err := writeFileAtomic(filePath, []byte(content)); err != nil {
		return err
	}

	// 更新配置信息
	w.PluginLLMs.LastUpdate = time.Now().Unix()
	w.PluginLLMs.FileStatus = true

	return nil
}

func (w *Website) CheckLLMsUpdateFrequency() {
	// 未开启LLMs
	if w.PluginLLMs == nil || !w.PluginLLMs.Open {
		return
	}
	// 每天更新一次
	if w.PluginLLMs.UpdateFrequency == 1 {
		_ = w.LLMsBuild()
		return
	}
	// 每周更新一次
	if w.PluginLLMs.UpdateFrequency == 2 && time.Now().Weekday() == time.Sunday {
		_ = w.LLMsBuild()
		return
	}
}
