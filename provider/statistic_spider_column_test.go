package provider

import (
	"fmt"
	"reflect"
	"regexp"
	"strconv"
	"testing"

	"kandaoni.com/anqicms/library"
	"kandaoni.com/anqicms/model"
)

var spiderColumnWidthRe = regexp.MustCompile(`varchar\((\d+)\)`)

// spiderCountJSONEstimate 估算 statistic_logs.spider_count 写入 JSON 的最坏长度：
// 每个品牌一个键，计数按 5 位数计（单日单来源十万次足够）。
func spiderCountJSONEstimate() (need int, brands int) {
	seen := make(map[string]struct{})
	need = 2 // {}
	for _, v := range library.SpiderNames {
		if _, ok := seen[v.Val]; ok {
			continue
		}
		seen[v.Val] = struct{}{}
		need += len(`"` + v.Val + `":99999,`)
	}
	return need, len(seen)
}

// spiderCountDeclaredWidth 从 model 的 gorm tag 读真实声明列宽，而不是在测试里另写一个数字。
// 项目里吃过"注释/常量写一份、真实 DDL 另一份"的亏（见 AGENTS.md 硬教训 2）。
func spiderCountDeclaredWidth() (int, error) {
	f, ok := reflect.TypeOf(model.StatisticLog{}).FieldByName("SpiderCount")
	if !ok {
		return 0, fmt.Errorf("model.StatisticLog 缺少 SpiderCount 字段")
	}
	tag := f.Tag.Get("gorm")
	m := spiderColumnWidthRe.FindStringSubmatch(tag)
	if len(m) != 2 {
		return 0, fmt.Errorf("SpiderCount 的 gorm tag 里没有 varchar(N)：%q", tag)
	}
	return strconv.Atoi(m[1])
}

// 蜘蛛种类每多一种，spider_count 的 JSON 就多一个键。列宽不够会直接写不进统计行，
// 而且要等线上有人抓取才暴露，所以在这里用真实 gorm tag 卡住。
func TestSpiderCountColumnFitsAllBrands(t *testing.T) {
	width, err := spiderCountDeclaredWidth()
	if err != nil {
		t.Fatal(err)
	}
	need, brands := spiderCountJSONEstimate()
	t.Logf("spider_count 声明列宽 %d，%d 个品牌最坏估算 %d 字节", width, brands, need)
	if need > width {
		t.Fatalf("spider_count 需要 %d 字节，列宽只有 %d（%d 个品牌），统计写入会失败", need, width, brands)
	}
}

// 反向对照：同一个估算器面对旧列宽 varchar(250) 必须报"装不下"。
// 没有这条，正向断言可能永远成立（估算值被改小、或列宽被写成大数）而不自知。
func TestSpiderCountColumnReverseControl(t *testing.T) {
	need, brands := spiderCountJSONEstimate()
	if need <= 250 {
		t.Fatalf("估算值 %d（%d 个品牌）没超过旧列宽 250，反向对照失效", need, brands)
	}
	if need > 1000 {
		t.Fatalf("估算值 %d 已超过 1000，正向断言会红：确认该加宽列宽还是该收敛品牌数", need)
	}
}
