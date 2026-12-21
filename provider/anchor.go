package provider

import (
	"bytes"
	"fmt"
	"io"
	"kandaoni.com/anqicms/library/dialect"
	"log"
	"math"
	"mime/multipart"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"golang.org/x/net/html"
	"kandaoni.com/anqicms/library"
	"kandaoni.com/anqicms/model"
	"kandaoni.com/anqicms/request"
)

const AnchorCacheKey = "anchor_list"

type AnchorCSV struct {
	Title  string `csv:"title"`
	Link   string `csv:"link"`
	Weight int    `csv:"weight"`
}

func (w *Website) GetAnchorList(keyword string, currentPage, pageSize int) ([]*model.Anchor, int64, error) {
	var anchors []*model.Anchor
	offset := (currentPage - 1) * pageSize
	var total int64

	builder := w.DB.Model(&model.Anchor{}).Order("id desc")
	if keyword != "" {
		//模糊搜索
		builder = builder.Where(dialect.Like(builder, "(`title` like ? OR `link` like ?)"), "%"+keyword+"%", "%"+keyword+"%")
	}

	err := builder.Count(&total).Limit(pageSize).Offset(offset).Find(&anchors).Error
	if err != nil {
		return nil, 0, err
	}

	return anchors, total, nil
}

func (w *Website) GetAllAnchors() ([]*model.Anchor, error) {
	var anchors []*model.Anchor
	// 先从缓存中读取
	err := w.Cache.Get(AnchorCacheKey, &anchors)
	if err == nil {
		return anchors, nil
	}
	err = w.DB.Model(&model.Anchor{}).Order("weight desc").Find(&anchors).Error
	if err != nil {
		return nil, err
	}
	_ = w.Cache.Set(AnchorCacheKey, anchors, 3600)

	return anchors, nil
}

func (w *Website) GetAnchorById(id uint) (*model.Anchor, error) {
	var anchor model.Anchor

	err := w.DB.Where(dialect.Q(w.DB, "`id` = ?"), id).First(&anchor).Error
	if err != nil {
		return nil, err
	}

	return &anchor, nil
}

func (w *Website) GetAnchorByTitle(title string) (*model.Anchor, error) {
	var anchor model.Anchor

	err := w.DB.Where(dialect.Q(w.DB, "`title` = ?"), title).First(&anchor).Error
	if err != nil {
		return nil, err
	}

	return &anchor, nil
}

func (w *Website) ImportAnchors(file multipart.File, info *multipart.FileHeader) (string, error) {
	buff, err := io.ReadAll(file)
	if err != nil {
		return "", err
	}

	lines := strings.Split(string(buff), "\n")
	var total int
	for i, line := range lines {
		line = strings.TrimSpace(line)
		// 格式：title, link, weight
		if i == 0 {
			continue
		}
		values := strings.Split(line, ",")
		if len(values) < 3 {
			continue
		}
		title := strings.TrimSpace(values[0])
		if title == "" {
			continue
		}
		anchor, err := w.GetAnchorByTitle(title)
		if err != nil {
			//表示不存在
			anchor = &model.Anchor{
				Title:  title,
				Status: 1,
			}
			total++
		}
		anchor.Link = strings.TrimPrefix(values[1], w.System.BaseUrl)
		anchor.Weight, _ = strconv.Atoi(values[2])

		anchor.Save(w.DB)
	}
	w.Cache.Delete(AnchorCacheKey)

	return w.Tr("SuccessfullyImportedAnchorTexts", total), nil
}

func (w *Website) DeleteAnchor(anchor *model.Anchor) error {
	err := w.DB.Delete(anchor).Error
	if err != nil {
		return err
	}
	w.Cache.Delete(AnchorCacheKey)
	//清理已经存在的anchor
	go w.CleanAnchor(anchor)

	return nil
}

func (w *Website) CleanAnchor(anchor *model.Anchor) {
	var anchorData []*model.AnchorData
	err := w.DB.Where(dialect.Q(w.DB, "`anchor_id` = ?"), anchor.Id).Find(&anchorData).Error
	if err != nil {
		return
	}

	anchorIdStr := strconv.FormatUint(uint64(anchor.Id), 10)

	for _, data := range anchorData {
		//处理archive
		archiveData, err := w.GetArchiveDataById(data.ItemId)
		if err != nil {
			continue
		}
		// 清理 anchor，由于不支持匹配模式 \1 ，因此，需要分开执行
		clean := false
		// a
		re, _ := regexp.Compile(`(?i)<a.*?data-anchor="(\d+)".*?>(.*?)</a>`)
		archiveData.Content = re.ReplaceAllStringFunc(archiveData.Content, func(s string) string {
			match := re.FindStringSubmatch(s)
			if len(match) < 3 {
				return s
			}
			if match[1] == anchorIdStr {
				//清理它
				clean = true
				return match[2]
			}
			return s
		})
		// strong
		re, _ = regexp.Compile(`(?i)<strong.*?data-anchor="(\d+)".*?>(.*?)</strong>`)
		archiveData.Content = re.ReplaceAllStringFunc(archiveData.Content, func(s string) string {
			match := re.FindStringSubmatch(s)
			if len(match) < 3 {
				return s
			}
			if match[1] == anchorIdStr {
				//清理它
				clean = true
				return match[2]
			}
			return s
		})
		// 清理Markdown
		// [keyword](url)
		re, _ = regexp.Compile(`(?i)(.?)\[(.*?)]\((.*?)\)`)
		archiveData.Content = re.ReplaceAllStringFunc(archiveData.Content, func(s string) string {
			match := re.FindStringSubmatch(s)
			if len(match) < 4 {
				return s
			}
			if match[2] == anchor.Title && match[3] == anchor.Link {
				//清理它
				clean = true
				return match[2]
			}
			return s
		})
		// **Keyword**
		re, _ = regexp.Compile(`(?i)\*\*(.*?)\*\*`)
		archiveData.Content = re.ReplaceAllStringFunc(archiveData.Content, func(s string) string {
			match := re.FindStringSubmatch(s)
			if len(match) < 2 {
				return s
			}
			if match[1] == anchor.Title {
				//清理它
				clean = true
				return match[1]
			}
			return s
		})
		//清理完毕，更新
		if clean {
			//更新内容
			w.DB.Save(archiveData)
		}
		//删除当前item
		w.DB.Unscoped().Delete(data)
	}
}

func (w *Website) ChangeAnchor(anchor *model.Anchor, changeTitle bool) {
	w.Cache.Delete(AnchorCacheKey)
	//如果锚文本更改了名称，需要移除已经生成锚文本
	if changeTitle {
		//清理anchor
		w.CleanAnchor(anchor)

		//更新替换数量
		anchor.ReplaceCount = 0
		w.DB.Save(anchor)
		return
	}
	//其他当做更改了连接
	//如果锚文本只更改了连接，则需要重新替换新的连接
	var anchorData []*model.AnchorData
	err := w.DB.Where(dialect.Q(w.DB, "`anchor_id` = ?"), anchor.Id).Find(&anchorData).Error
	if err != nil {
		return
	}

	anchorIdStr := strconv.FormatUint(uint64(anchor.Id), 10)

	for _, data := range anchorData {
		//处理archive
		archiveData, err := w.GetArchiveDataById(data.ItemId)
		if err != nil {
			continue
		}
		update := false
		re, _ := regexp.Compile(`(?i)<a.*?data-anchor="(\d+)".*?>(.*?)</a>`)
		archiveData.Content = re.ReplaceAllStringFunc(archiveData.Content, func(s string) string {
			match := re.FindStringSubmatch(s)
			if len(match) < 3 {
				return s
			}
			if match[1] == anchorIdStr {
				// 更换链接
				re2, _ := regexp.Compile(`(?i)<a.*?href="(.+?)".*?>(.*?)</a>`)
				match = re2.FindStringSubmatch(s)
				if len(match) > 2 {
					update = true
					s = strings.Replace(s, match[1], anchor.Link, 1)
				}
			}
			return s
		})
		// [keyword](url)
		re, _ = regexp.Compile(`(?i)(.?)\[(.*?)]\((.*?)\)`)
		archiveData.Content = re.ReplaceAllStringFunc(archiveData.Content, func(s string) string {
			match := re.FindStringSubmatch(s)
			if len(match) < 4 {
				return s
			}
			if match[2] == anchor.Title && match[1] != "!" {
				//更换链接
				s = strings.Replace(s, match[3], anchor.Link, 1)
			}
			return s
		})
		//更新完毕，更新
		if update {
			//更新内容
			w.DB.Save(archiveData)
		}
	}
}

// SaveAnchor 保存锚文本，并立刻失效锚文本列表缓存。
//
// 新增/修改锚文本必须走它，不要直接 model.Anchor.Save：替换正文取词走的是
// GetAllAnchors，那份列表带 1 小时缓存（AnchorCacheKey）。后台加完锚文本却不清缓存，
// 接下来一小时发布的文章都用不上这个词，而「过一阵又自己好了」让人极难归因。
func (w *Website) SaveAnchor(anchor *model.Anchor) error {
	if err := anchor.Save(w.DB); err != nil {
		return err
	}
	w.Cache.Delete(AnchorCacheKey)

	return nil
}

// ReplaceAnchor 单个替换
func (w *Website) ReplaceAnchor(anchor *model.Anchor) {
	w.Cache.Delete(AnchorCacheKey)
	//交由下方执行
	if anchor == nil {
		w.ReplaceAnchors(nil)
	} else {
		w.ReplaceAnchors([]*model.Anchor{anchor})
	}
}

// ReplaceAnchors 批量替换。
//
// ⚠ 这是后台「批量更新锚文本」按钮的实现，跑在 `go` 出去的 goroutine 里，
// **调用方必须用 site.Async() 摘掉请求 ctx**（见 Website.Async 的注释）。
// 挂着请求 ctx 调它，一请求返回，每篇 GetArchiveDataById 都 context canceled，
// 表现出来就是「点了批量更新，只有前几篇有变化」。
func (w *Website) ReplaceAnchors(anchors []*model.Anchor) {
	if len(anchors) == 0 {
		anchors, _ = w.GetAllAnchors()
		if len(anchors) == 0 {
			//没有关键词，终止执行
			return
		}
	}

	//先遍历文章、产品，添加锚文本
	//每次取100个
	limit := 100
	lastId := int64(0)
	var done, failed int
	startAt := time.Now()

	for {
		var archives []*model.Archive
		// 查询错误必须显式处理：静默失败会让任务看起来「执行成功但没效果」，
		// 而 lastId 不前进时下一轮又会重复取同一批，白白空转。
		err := w.DB.Where(dialect.Q(w.DB, "`id` > ?"), lastId).Order("id asc").Limit(limit).Find(&archives).Error
		if err != nil {
			log.Printf("[anchor] 批量替换中断：读取文章列表失败（lastId=%d）：%v", lastId, err)
			break
		}
		if len(archives) == 0 {
			break
		}
		//加下一轮
		lastId = archives[len(archives)-1].Id
		for _, v := range archives {
			//执行替换
			link := w.GetUrl("archive", v, 0)
			if w.ReplaceContent(anchors, "archive", v.Id, link) == "" {
				// ReplaceContent 失败时返回空串，不区分「无改动」和「读不到正文」，
				// 这里统一记为失败，至少能在日志里看到「有多少篇被跳过」。
				failed++
				continue
			}
			done++
		}
	}

	log.Printf("[anchor] 批量替换结束：处理 %d 篇，失败 %d 篇，锚文本 %d 条，耗时 %s",
		done+failed, failed, len(anchors), time.Since(startAt).Round(time.Millisecond))
}

func (w *Website) compileAnchors(anchors []*model.Anchor) {
	if len(anchors) == 0 {
		w.anchorAcMatcher = nil
		return
	}

	titles := make([]string, len(anchors))
	data := make([]interface{}, len(anchors))
	for i, anchor := range anchors {
		titles[i] = anchor.Title
		data[i] = anchor
	}

	w.anchorAcMatcher = library.NewAhoCorasickWithData(titles, data)
}

// ReplaceContentText 把正文里的锚文本关键词替换成链接，返回替换结果与是否有改动。
//
// 需要知道命中了哪些锚文本时用 replaceContentTextWithHits：
// markdown 分支生成的是 `[关键词](链接)`，**不带 data-anchor 属性**，
// 事后靠正则扫 data-anchor 是扫不到的（这个坑让 markdown 站点的
// anchor_data 表长期为空，详见 ReplaceContent 的注释）。
func (w *Website) ReplaceContentText(anchors []*model.Anchor, content string, link string) (string, bool) {
	out, _, modified := w.replaceContentTextWithHits(anchors, content, link)
	return out, modified
}

// replaceContentTextWithHits 是 ReplaceContentText 的实现，额外返回本次命中的锚文本 ID。
// 重复出现的关键词被加粗时同样计入（与旧版「扫 data-anchor」的口径一致）。
func (w *Website) replaceContentTextWithHits(anchors []*model.Anchor, content string, link string) (string, []uint, bool) {
	link = strings.TrimPrefix(link, w.System.BaseUrl)
	if len(anchors) == 0 {
		anchors, _ = w.GetAllAnchors()
		if len(anchors) == 0 {
			//没有关键词，终止执行
			return content, nil, false
		}
	}

	w.compileAnchors(anchors)
	if w.anchorAcMatcher == nil {
		return content, nil, false
	}

	// 获取纯文本字数
	stripedContent := library.StripTags(content)
	contentLen := len([]rune(stripedContent))
	// 密度是局部量，不要就地改 w.PluginAnchor：clone 出来的站点与全局实例共享
	// 同一个 PluginAnchor 指针，就地赋值会把「默认值修正」写进站点配置。
	// 默认 100 与后台设置页、config.PluginAnchorConfig 的注释保持一致
	// （这里原来写的是 <20→200，等于默认密度只有文档承诺的一半，
	//  同样的文章只能拿到一半的锚文本数量）。
	density := w.PluginAnchor.AnchorDensity
	if density < 10 {
		density = 100
	}

	// 判断是否是Markdown，如果开头是标签，则认为不是Markdown
	isMarkdown := false
	if !strings.HasPrefix(strings.TrimSpace(content), "<") {
		isMarkdown = true
	}
	// 最大可以替换的数量
	maxAnchorNum := int(math.Ceil(float64(contentLen) / float64(density)))
	if maxAnchorNum < 1 {
		maxAnchorNum = 1
	}

	isModified := false
	// 本次命中的锚文本 ID：markdown 分支生成 `[文字](链接)` 没有 data-anchor 属性，
	// 只能在这里顺手记下来，否则调用方无法回填 anchor_data。
	var hits []uint
	// replacedCount 是「本次真正生成链接」的数量，用它判密度上限。
	//
	// 不能用 len(existsKeywords)：那个 map 除了记录本次替换过的词，还预填了正文里
	// 原有的所有 <a> 文本和 markdown 链接文本（用来避免给已加链接的词再加一个）。
	// 一篇文章自带的目录、外链、参考链接会把这些位置占满，于是
	// len(existsKeywords) >= maxAnchorNum 在第一次替换前就成立，整篇一个锚文本都加不上。
	// 命中重复词时的加粗也不该计入密度 —— 密度说的是「多少个锚文本链接」。
	replacedCount := 0
	existsKeywords := make(map[string]bool, maxAnchorNum*2)
	noStrongTag := w.PluginAnchor.NoStrongTag != 0
	if isMarkdown {
		// Markdown的处理方式
		var replaceMdText = func(text string, addStrongTag bool) string {
			if len(text) == 0 || replacedCount >= maxAnchorNum {
				return text
			}

			textBytes := []byte(text)
			newTextBytes := w.anchorAcMatcher.ReplaceAll(textBytes, func(match library.ACMatch) []byte {
				if replacedCount >= maxAnchorNum {
					return match.Pattern
				}

				anchor := match.Data.(*model.Anchor)
				titleLower := strings.ToLower(anchor.Title)

				// 检查单词边界（针对英文）
				if CheckContentIsEnglish(anchor.Title) {
					// 检查前后是否是字母或数字
					if match.Start > 0 {
						prev, _ := utf8.DecodeLastRune(textBytes[:match.Start])
						if unicode.IsLetter(prev) || unicode.IsDigit(prev) {
							return match.Pattern
						}
					}
					if match.End < len(textBytes) {
						next, _ := utf8.DecodeRune(textBytes[match.End:])
						if unicode.IsLetter(next) || unicode.IsDigit(next) {
							return match.Pattern
						}
					}
				}

				if !existsKeywords[titleLower] {
					existsKeywords[titleLower] = true
					isModified = true
					hits = append(hits, anchor.Id)
					replacedCount++
					return []byte(fmt.Sprintf("[%s](%s)", string(match.Pattern), anchor.Link))
				} else if addStrongTag {
					isModified = true
					hits = append(hits, anchor.Id)
					return []byte(fmt.Sprintf("**%s**", string(match.Pattern)))
				}
				return match.Pattern
			})

			return string(newTextBytes)
		}

		reg, _ := regexp.Compile("(?i)<a[^>]*>(.*?)</a>")
		matches := reg.FindAllStringSubmatch(content, -1)
		for _, match := range matches {
			if len(match) > 1 {
				existsKeywords[strings.ToLower(match[1])] = true
			}
		}
		// [keyword](url)
		reg, _ = regexp.Compile(`(?i)(.?)\[(.*?)]\((.*?)\)`)
		matches = reg.FindAllStringSubmatch(content, -1)
		for _, match := range matches {
			if len(match) > 2 && match[1] != "!" {
				existsKeywords[strings.ToLower(match[2])] = true
			}
		}
		var newText bytes.Buffer
		// 逐行处理
		skipLineStart := -1
		contents := strings.Split(strings.TrimSpace(content), "\n")
		for i, line := range contents {
			// 跳过 # 开头的行，连续跳过 ``` 的行
			if strings.HasPrefix(strings.TrimSpace(line), "#") {
				newText.WriteString(line + "\n")
				continue
			} else if strings.HasPrefix(strings.TrimSpace(line), "```") {
				if skipLineStart == -1 {
					skipLineStart = i
				} else {
					skipLineStart = -1
				}
				newText.WriteString(line + "\n")
				continue
			} else if skipLineStart != -1 {
				newText.WriteString(line + "\n")
				continue
			}
			// 跳过html标签
			if strings.HasPrefix(line, "<") && strings.HasSuffix(line, ">") {
				newText.WriteString(line + "\n")
				continue
			}
			if replacedCount >= maxAnchorNum {
				// 已达到上限，不再继续
				newText.WriteString(line + "\n")
				continue
			}
			// 跳过 ` `、** **、[...] 和 (...)
			re, _ := regexp.Compile("`.*?`|\\*\\*.*?\\*\\*|\\[.*?]|\\(.*?\\)|<.*>")
			matchIdx := re.FindAllStringIndex(line, -1)
			if len(matchIdx) > 0 {
				var subText bytes.Buffer
				lastIndex := 0
				for _, match := range matchIdx {
					// 添加匹配前的文本
					subText.WriteString(replaceMdText(line[lastIndex:match[0]], w.PluginAnchor.NoStrongTag == 0))
					subText.WriteString(line[match[0]:match[1]])
					lastIndex = match[1]
				}
				// 添加剩余文本
				subText.WriteString(replaceMdText(line[lastIndex:], w.PluginAnchor.NoStrongTag == 0))
				line = subText.String()
			} else {
				// 整段处理
				line = replaceMdText(line, w.PluginAnchor.NoStrongTag == 0)
			}
			newText.WriteString(line)
			newText.WriteString("\n")
		}
		if isModified {
			content = newText.String()
		}
	} else {
		// 在处理内容之前，预先查找所有已有的锚文本
		//所有的a标签计数，并替换掉
		reg, _ := regexp.Compile("(?i)<a[^>]*>(.*?)</a>")
		aMatches := reg.FindAllStringSubmatch(content, -1)
		for _, match := range aMatches {
			if len(match) > 1 {
				existsKeywords[strings.ToLower(match[1])] = true
			}
		}
		// 处理html
		doc, err := html.Parse(strings.NewReader(content))
		if err != nil {
			return content, nil, false
		}
		// 创建已处理节点的映射，避免重复替换
		processedNodes := make(map[*html.Node]bool)
		skipTags := map[string]bool{"a": true, "code": true, "pre": true, "h1": true, "h2": true, "h3": true, "h4": true, "h5": true, "h6": true, "strong": true, "em": true, "b": true, "i": true, "u": true, "s": true, "del": true, "ins": true, "mark": true}
		// 遍历并处理文本节点
		var traverse func(*html.Node)
		traverse = func(n *html.Node) {
			if n.Type == html.TextNode && !isInsideTag(n, skipTags) && !processedNodes[n] {
				if replacedCount >= maxAnchorNum {
					// 已达到上限，不再继续
					return
				}

				textBytes := []byte(n.Data)
				modified := false
				newTextBytes := w.anchorAcMatcher.ReplaceAll(textBytes, func(match library.ACMatch) []byte {
					if replacedCount >= maxAnchorNum {
						return match.Pattern
					}

					anchor := match.Data.(*model.Anchor)
					titleLower := strings.ToLower(anchor.Title)

					// 检查单词边界（针对英文）
					if CheckContentIsEnglish(anchor.Title) {
						if match.Start > 0 {
							prev, _ := utf8.DecodeLastRune(textBytes[:match.Start])
							if unicode.IsLetter(prev) || unicode.IsDigit(prev) {
								return match.Pattern
							}
						}
						if match.End < len(textBytes) {
							next, _ := utf8.DecodeRune(textBytes[match.End:])
							if unicode.IsLetter(next) || unicode.IsDigit(next) {
								return match.Pattern
							}
						}
					}

					if !existsKeywords[titleLower] {
						existsKeywords[titleLower] = true
						modified = true
						hits = append(hits, anchor.Id)
						replacedCount++
						return []byte(fmt.Sprintf("<a href=\"%s\" data-anchor=\"%d\">%s</a>", anchor.Link, anchor.Id, string(match.Pattern)))
					} else if !noStrongTag {
						modified = true
						hits = append(hits, anchor.Id)
						return []byte(fmt.Sprintf("<strong data-anchor=\"%d\">%s</strong>", anchor.Id, string(match.Pattern)))
					}
					return match.Pattern
				})

				if modified {
					isModified = true
					// 创建新的文本节点
					parent := n.Parent
					newNodes, err := html.ParseFragment(strings.NewReader(string(newTextBytes)), parent)
					if err == nil {
						// 替换原节点
						for _, newNode := range newNodes {
							parent.InsertBefore(newNode, n)
							processedNodes[newNode] = true
						}
						parent.RemoveChild(n)
						return
					}
				}
			}

			// 递归处理子节点
			for c := n.FirstChild; c != nil; c = c.NextSibling {
				traverse(c)
			}
		}

		traverse(doc)
		if isModified {
			// 将处理后的文档转换回字符串
			var buf bytes.Buffer
			err = html.Render(&buf, doc)
			if err != nil {
				return content, nil, false
			}
			content = buf.String()
			// 只要body部分
			re2, _ := regexp.Compile(`(?is)<body>(.*)</body>`)
			content2 := re2.FindStringSubmatch(content)
			if len(content2) > 0 {
				content = content2[1]
			}
		}
	}

	return content, hits, isModified
}

// isInsideTag 检查节点是否在指定节点内
func isInsideTag(n *html.Node, tagNames map[string]bool) bool {
	for p := n.Parent; p != nil; p = p.Parent {
		if p.Type == html.ElementNode && tagNames[p.Data] {
			return true
		}
	}
	return false
}

func (w *Website) ReplaceContent(anchors []*model.Anchor, itemType string, itemId int64, link string) string {
	link = strings.TrimPrefix(link, w.System.BaseUrl)
	if len(anchors) == 0 {
		anchors, _ = w.GetAllAnchors()
		if len(anchors) == 0 {
			//没有关键词，终止执行
			return ""
		}
	}

	archiveData, err := w.GetArchiveDataById(itemId)
	if err != nil {
		return ""
	}
	content, hits, isModified := w.replaceContentTextWithHits(anchors, archiveData.Content, link)

	if isModified {
		//内容有更新，执行更新
		//
		// 存回库前必须把 URL 还原：GetArchiveDataById 读正文时会做一次
		// ReplaceContentUrl(content, true)（把 /uploads 补成存储域名），
		// 直接 Save 会把补全后的绝对地址写进库 —— 每点一次批量替换，
		// 全站图片地址就被改写一遍，之后换存储/CDN 就全挂了。
		archiveData.Content = w.ReplaceContentUrl(content, false)
		w.DB.Save(archiveData)
		// 回填替换记录。
		//
		// 命中 id 以 replaceContentTextWithHits 的返回值为准，**不能只扫 data-anchor**：
		// markdown 分支生成的是 `[关键词](链接)`，没有 data-anchor 属性，纯靠正则扫
		// 会让 markdown 站点的 anchor_data 永远为空 —— 后台「替换次数」恒 0，
		// 改锚文本链接时 ChangeAnchor 也找不到受影响文档，旧链接永远更新不掉。
		// 正则扫描保留为兜底（历史数据里可能已有带 data-anchor 的 html 链接）。
		var anchorIds = map[uint]struct{}{}
		for _, anchorId := range hits {
			if anchorId > 0 {
				anchorIds[anchorId] = struct{}{}
			}
		}
		re, _ := regexp.Compile(`data-anchor="(\d+)"`)
		matches := re.FindAllStringSubmatch(content, -1)
		for _, match := range matches {
			anchorId, _ := strconv.ParseInt(match[1], 10, 64)
			if anchorId > 0 {
				anchorIds[uint(anchorId)] = struct{}{}
			}
		}
		for anchorId := range anchorIds {
			//插入记录
			anchorData := &model.AnchorData{
				AnchorId: anchorId,
				ItemType: itemType,
				ItemId:   itemId,
			}
			w.DB.Where(dialect.Q(w.DB, "`anchor_id` = ? and `item_type` = ? and `item_id` = ?"), anchorId, itemType, itemId).FirstOrCreate(anchorData)
			//更新计数
			var count int64
			w.DB.Model(&model.AnchorData{}).Where(dialect.Q(w.DB, "`anchor_id` = ?"), anchorId).Count(&count)
			w.DB.Model(&model.Anchor{}).Where(dialect.Q(w.DB, "`id` = ?"), anchorId).UpdateColumn("replace_count", count)
		}
	}

	return content
}

func (w *Website) AutoInsertAnchor(archiveId int64, keywords, link string) {
	link = strings.TrimPrefix(link, w.System.BaseUrl)
	keywords = strings.ReplaceAll(keywords, "，", ",")
	keywords = strings.ReplaceAll(keywords, "_", ",")

	keywordArr := strings.Split(keywords, ",")
	for _, v := range keywordArr {
		v = strings.TrimSpace(v)
		if v == "" {
			continue
		}
		_, err := w.GetAnchorByTitle(v)
		if err != nil {
			//插入新的
			anchor := &model.Anchor{
				Title:     v,
				Link:      link,
				ArchiveId: archiveId,
				Status:    1,
			}
			w.DB.Save(anchor)
		}
	}
	w.Cache.Delete(AnchorCacheKey)
}

func (w *Website) InsertTitleToAnchor(req *request.PluginAnchorAddFromTitle) error {
	if req.Type == "category" {
		// from category
		var categories []*model.Category
		w.DB.Where(dialect.Q(w.DB, "`id` IN (?)"), req.Ids).Find(&categories)
		for _, category := range categories {
			category.Link = w.GetUrl(PatternCategory, category, 0)
			w.AutoInsertAnchor(0, category.Title, category.Link)
		}
	} else if req.Type == "archive" {
		var archives []*model.Archive
		w.DB.Where(dialect.Q(w.DB, "`id` IN (?)"), req.Ids).Find(&archives)
		for _, archive := range archives {
			archive.Link = w.GetUrl(PatternArchive, archive, 0)
			w.AutoInsertAnchor(archive.Id, archive.Title, archive.Link)
		}
	} else if req.Type == "tag" {
		var tags []*model.Tag
		w.DB.Where(dialect.Q(w.DB, "`id` IN (?)"), req.Ids).Find(&tags)
		for _, tag := range tags {
			tag.Link = w.GetUrl(PatternTag, tag, 0)
			w.AutoInsertAnchor(int64(tag.Id), tag.Title, tag.Link)
		}
	}
	w.Cache.Delete(AnchorCacheKey)

	return nil
}
