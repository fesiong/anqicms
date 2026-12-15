package provider

import (
	"strings"
	"testing"

	"kandaoni.com/anqicms/config"
	"kandaoni.com/anqicms/model"
)

// seedRegions 把内置区域种子转成模型行，供纯函数版的索引构建使用。
//
// 直接用种子数据（而不是库里现成的行）是为了让测试不依赖本地库状态：
// 库里可能残留旧拼音（导入是幂等的、不会覆盖），种子才是唯一真相。
func seedRegions(t *testing.T) []*model.GeoRegion {
	t.Helper()
	seed, err := config.RegionSeeds()
	if err != nil {
		t.Fatalf("读取区域种子失败：%v", err)
	}
	rows := make([]*model.GeoRegion, 0, len(seed.Regions))
	for _, item := range seed.Regions {
		rows = append(rows, &model.GeoRegion{
			Id:         uint(item.Id),
			ParentId:   uint(item.ParentId),
			Name:       item.Name,
			Code:       item.Code,
			Pinyin:     item.Pinyin,
			PinyinAbbr: item.PinyinAbbr,
			Level:      uint(item.Level),
			IsCity:     uint(item.IsCity),
			Status:     1,
		})
	}
	return rows
}

// TestUniqueRegionTokenPrefersShortestUniqueSuffix 锁定 token 的取法。
//
// 分站子域名是 {区域拼音}-{业务码}-{站点短码}，区域拼音必须「短但全局唯一」：
// 短到能被用户记住，长到不与全国其它区县撞车。
func TestUniqueRegionTokenPrefersShortestUniqueSuffix(t *testing.T) {
	index := buildGeoRegionIndex(seedRegions(t))

	cases := []struct {
		id   uint
		name string
		want string
	}{
		{350203, "思明区", "siming"},             // 全国唯一 → 用短拼音
		{110105, "北京朝阳区", "beijing-zhaoyang"}, // zhaoyang 重名 → 带上父级
		{220104, "长春朝阳区", "changchun-zhaoyang"},
	}
	for _, c := range cases {
		region := index.byId[c.id]
		if region == nil {
			t.Fatalf("种子里找不到 %s（id=%d）", c.name, c.id)
		}
		got := uniqueRegionToken(index, region)
		if got != c.want {
			t.Errorf("%s 的 token 期望 %q，实际 %q", c.name, c.want, got)
		}
	}
}

// TestUniqueRegionTokenIsGloballyUnique 锁定「全国唯一」这条硬约束。
//
// 这是子域名的地基：只要有两个区域的 token 相同，批量建站就会撞子域名，
// 而撞车表现为「其中一个分站域名被别人占了」，排查成本极高。
func TestUniqueRegionTokenIsGloballyUnique(t *testing.T) {
	index := buildGeoRegionIndex(seedRegions(t))

	tokens := make(map[string]string, 4000)
	for _, region := range index.byId {
		token := uniqueRegionToken(index, region)
		if token == "" {
			t.Errorf("区域 %s（id=%d）算不出 token", region.Name, region.Id)
			continue
		}
		if prev, dup := tokens[token]; dup {
			t.Errorf("token %q 撞车：%s 与 %s", token, prev, region.Name)
			continue
		}
		tokens[token] = region.Name
	}
	if len(tokens) < 3000 {
		t.Errorf("只算出 %d 个 token，区域库规模对不上", len(tokens))
	}
}

// TestUniqueRegionTokenDisambiguatesSamePathByCode 锁定「整条拼音路径都相同」的兜底。
//
// 云安区/郁南县、临夏市/临夏县、和田市/和田县、伊宁市/伊宁县 ——
// 这几组连父级拼音都一样，往上加任何前缀都区分不开，只能用行政区划代码收尾。
func TestUniqueRegionTokenDisambiguatesSamePathByCode(t *testing.T) {
	index := buildGeoRegionIndex(seedRegions(t))

	groups := [][]uint{
		{445303, 445322}, // 云安区 / 郁南县
		{622901, 622921}, // 临夏市 / 临夏县
		{653201, 653221}, // 和田市 / 和田县
		{654002, 654021}, // 伊宁市 / 伊宁县
	}
	for _, ids := range groups {
		var tokens []string
		for _, id := range ids {
			region := index.byId[id]
			if region == nil {
				t.Fatalf("种子里找不到区域 id=%d", id)
			}
			tokens = append(tokens, uniqueRegionToken(index, region))
		}
		if tokens[0] == tokens[1] {
			t.Errorf("同拼音区域（%s / %s）算出了同一个 token %q",
				index.byId[ids[0]].Name, index.byId[ids[1]].Name, tokens[0])
		}
	}
}

// TestUniqueRegionTokenGuardFailsOnNaiveToken 是反向对照：
//
// 若实现退化成「只取短拼音、不查唯一性」，上面两条护栏必须变红。
// 这里用同样的种子数据跑一遍「朴素算法」，证明它一定撞车 ——
// 也就是说这些护栏不是空转的。
func TestUniqueRegionTokenGuardFailsOnNaiveToken(t *testing.T) {
	index := buildGeoRegionIndex(seedRegions(t))

	naive := func(region *model.GeoRegion) string {
		segs := index.pinyinPath(region)
		if len(segs) == 0 {
			return region.Pinyin
		}
		return segs[len(segs)-1]
	}

	seen := make(map[string]string, 4000)
	dupFound := 0
	for _, region := range index.byId {
		token := naive(region)
		if prev, dup := seen[token]; dup {
			if dupFound < 3 {
				t.Logf("朴素算法确实会撞车：%q 被 %s 与 %s 同时占用", token, prev, region.Name)
			}
			dupFound++
			continue
		}
		seen[token] = region.Name
	}
	if dupFound == 0 {
		t.Fatal("朴素算法竟没有撞车：种子数据或护栏口径变了，反向对照失效")
	}
}

// TestRegionTokenIsUsableAsSubdomain 锁定 token 的可用性。
//
// token 会直接拼进子域名，必须是纯小写字母/数字/连字符，
// 且不以连字符开头结尾 —— 否则拼出来的域名非法。
func TestRegionTokenIsUsableAsSubdomain(t *testing.T) {
	index := buildGeoRegionIndex(seedRegions(t))

	for _, region := range index.byId {
		token := uniqueRegionToken(index, region)
		if token == "" {
			continue
		}
		if token != strings.ToLower(token) {
			t.Errorf("区域 %s 的 token %q 含大写字母", region.Name, token)
		}
		if strings.HasPrefix(token, "-") || strings.HasSuffix(token, "-") {
			t.Errorf("区域 %s 的 token %q 以连字符开头/结尾，拼出的域名非法", region.Name, token)
		}
		for _, r := range token {
			if (r < 'a' || r > 'z') && (r < '0' || r > '9') && r != '-' {
				t.Errorf("区域 %s 的 token %q 含非法字符 %q", region.Name, token, string(r))
				break
			}
		}
	}
}
