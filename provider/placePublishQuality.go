package provider

import (
	"hash/fnv"
	"html"
	"math/bits"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"kandaoni.com/anqicms/config"
	"kandaoni.com/anqicms/model"
)

// 内容工厂发布质检的拒收原因码（R-820/R-821）。原因分布按这些码统计。
const (
	PlacePublishRejectSimhash         = "simhash"
	PlacePublishRejectBannedWords     = "banned_words"
	PlacePublishRejectPhoneMismatch   = "phone_mismatch"
	PlacePublishRejectCompanyMismatch = "company_mismatch"
)

var (
	placePublishPhoneRe         = regexp.MustCompile(`(?:\+?86[- ]?)?(?:1[3-9]\d{9}|0\d{2,3}[- ]?\d{7,8}|[48]00[- ]?\d{3}[- ]?\d{4})`)
	placePublishCompanySuffixRe = regexp.MustCompile(`(?:股份有限公司|有限责任公司|有限公司)`)
)

// PlacePublishBannedWords 取当前站点的质检禁用词表（R-820）。
// 未配置（nil）时回落 config 默认词表；显式空数组表示关闭该检查。
func (w *Website) PlacePublishBannedWords() []string {
	if w != nil && w.PluginPlace != nil && w.PluginPlace.PublishBannedWords != nil {
		return append([]string(nil), w.PluginPlace.PublishBannedWords...)
	}
	return config.DefaultPlacePublishBannedWords()
}

// normalizePlacePublishText 去 HTML、反转义实体、转小写，只保留文字与数字，
// 其它字符折叠为空格。SimHash 输入必须与页面标签/空白无关。
func normalizePlacePublishText(text string) string {
	text = html.UnescapeString(CleanTagsAndSpaces(text))
	text = strings.ToLower(text)
	var b strings.Builder
	lastSpace := true
	for _, r := range text {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
			lastSpace = false
		} else if !lastSpace {
			b.WriteByte(' ')
			lastSpace = true
		}
	}
	return strings.TrimSpace(b.String())
}

// SimHash64 计算文本的 64 位 SimHash。
// 中文不分词，按归一化文本的连续二字组（bigram）作为特征，权重按出现次数累加。
func SimHash64(text string) uint64 {
	norm := normalizePlacePublishText(text)
	if norm == "" {
		return 0
	}
	runes := []rune(norm)
	var weights [64]int
	addToken := func(tok string) {
		h := fnv.New64a()
		_, _ = h.Write([]byte(tok))
		v := h.Sum64()
		for i := 0; i < 64; i++ {
			if v&(uint64(1)<<uint(i)) != 0 {
				weights[i]++
			} else {
				weights[i]--
			}
		}
	}
	if len(runes) == 1 {
		addToken(string(runes))
	} else {
		for i := 0; i+1 < len(runes); i++ {
			addToken(string(runes[i : i+2]))
		}
	}
	var out uint64
	for i := 0; i < 64; i++ {
		if weights[i] > 0 {
			out |= uint64(1) << uint(i)
		}
	}
	return out
}

// HammingDistance64 计算两个 SimHash 的汉明距离。
func HammingDistance64(a, b uint64) int {
	return bits.OnesCount64(a ^ b)
}

// placePublishSimhashHit 判断候选文章与同一业务线下已发布文章是否存在
// 汉明距离 ≤3 的近重复（R-820）。只比较同一 biz_id 的分站文章正文。
func (w *Website) placePublishSimhashHit(bizId uint, contentHTML string) bool {
	if w == nil || w.DB == nil || bizId == 0 {
		return false
	}
	// 只比正文：不同分站/关键词的标题本来就不同，把标题纳入会把正常的同文改标题
	// 判成不相似，也会让真正的正文复制逃过阈值。
	candidate := SimHash64(contentHTML)
	if candidate == 0 {
		return false
	}
	var rows []struct {
		Id      int64
		Content string
	}
	err := w.DB.Table("archives AS a").
		Joins("INNER JOIN places AS p ON p.id = a.place_id").
		Joins("INNER JOIN archive_data AS d ON d.id = a.id").
		Where("p.biz_id = ?", bizId).
		Select("a.id AS id, d.content AS content").
		Limit(500).
		Scan(&rows).Error
	if err != nil {
		return false
	}
	for _, row := range rows {
		if row.Content == "" {
			continue
		}
		other := SimHash64(row.Content)
		if other == 0 {
			continue
		}
		if HammingDistance64(candidate, other) <= 3 {
			return true
		}
	}
	return false
}

func placePublishDigitsOnly(s string) string {
	var b strings.Builder
	for _, r := range s {
		if r >= '0' && r <= '9' {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// placePublishPhoneMismatch 检查正文出现的电话号码是否都来自 GeoEntity（R-820）。
func placePublishPhoneMismatch(entity *GeoEntity, text string) bool {
	if entity == nil {
		return false
	}
	allowed := make(map[string]struct{})
	for _, m := range placePublishPhoneRe.FindAllString(entity.Telephone, -1) {
		if d := placePublishDigitsOnly(m); len(d) >= 7 {
			allowed[d] = struct{}{}
		}
	}
	if len(allowed) == 0 {
		if d := placePublishDigitsOnly(entity.Telephone); len(d) >= 7 {
			allowed[d] = struct{}{}
		}
	}
	for _, m := range placePublishPhoneRe.FindAllString(text, -1) {
		d := placePublishDigitsOnly(m)
		if len(d) < 7 {
			continue
		}
		if _, ok := allowed[d]; ok {
			continue
		}
		matched := false
		for a := range allowed {
			if strings.HasSuffix(d, a) || strings.HasSuffix(a, d) {
				matched = true
				break
			}
		}
		if !matched {
			return true
		}
	}
	return false
}

func isPlacePublishCompanyRune(r rune) bool {
	if unicode.Is(unicode.Han, r) || unicode.IsLetter(r) || unicode.IsDigit(r) {
		return true
	}
	switch r {
	case '(', ')', '（', '）', '·', '-':
		return true
	}
	return false
}

// placePublishCompanyWindow 取公司后缀之前同一片段内的名称窗口（最多 40 个字符），
// 遇标点/空白即截断，避免把前文整句都算进公司名。
func placePublishCompanyWindow(text string, suffixStart int) string {
	prefix := text[:suffixStart]
	start := len(prefix)
	count := 0
	for start > 0 && count < 40 {
		r, size := utf8.DecodeLastRuneInString(prefix[:start])
		if !isPlacePublishCompanyRune(r) {
			break
		}
		start -= size
		count++
	}
	return prefix[start:]
}

// placePublishCompanyMismatch 检查正文里出现的「有限公司」类公司名是否与
// GeoEntity 的 Name/LegalName 一致（R-820）。
func placePublishCompanyMismatch(entity *GeoEntity, text string) bool {
	if entity == nil {
		return false
	}
	names := nonEmptyStrings([]string{entity.LegalName, entity.Name})
	if len(names) == 0 {
		return false
	}
	for _, loc := range placePublishCompanySuffixRe.FindAllStringIndex(text, -1) {
		window := placePublishCompanyWindow(text, loc[0]) + text[loc[0]:loc[1]]
		matched := false
		for _, name := range names {
			if name != "" && strings.Contains(window, name) {
				matched = true
				break
			}
		}
		if !matched {
			return true
		}
	}
	return false
}

// CheckPlacePublishQuality 对一篇待发布草稿做内容工厂质检（R-820）。
// 返回空串表示通过，否则返回拒收原因码（按固定优先级只返回首个命中）。
func (w *Website) CheckPlacePublishQuality(place *model.Place, title, contentHTML string) string {
	if w == nil {
		return ""
	}
	text := CleanTagsAndSpaces(contentHTML)

	// 1) 同 biz_id SimHash 汉明距离 ≤3 拒收重写。
	if place != nil && place.BizId > 0 && w.placePublishSimhashHit(place.BizId, contentHTML) {
		return PlacePublishRejectSimhash
	}
	// 2) 禁用词表落配置（默认 最/第一/国家级/100%）。
	words := w.PlacePublishBannedWords()
	if len(words) > 0 {
		if hits := newPhraseMatcher(words).Match(title + "\n" + text); len(hits) > 0 {
			return PlacePublishRejectBannedWords
		}
	}
	// 3) 正文电话/公司名与 GeoEntity 不一致阻断发布。
	entity := w.GeoEntity()
	if entity != nil {
		if placePublishPhoneMismatch(entity, text) {
			return PlacePublishRejectPhoneMismatch
		}
		if placePublishCompanyMismatch(entity, text) {
			return PlacePublishRejectCompanyMismatch
		}
	}
	return ""
}
