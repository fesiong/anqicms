package geo

import "testing"

// TestCheckCatalogIsConsistent 锁住检查目录的结构约束。
//
// 权重合计必须为 100：改权重时最容易犯的错是「加了一项忘了从别处扣」，
// 结果分数上限变成 105，报告里 100 分制直接失真。
// 反向对照：把 G-02 的 Weight 从 5 改成 6，本测试立即变红（合计 101）。
func TestCheckCatalogIsConsistent(t *testing.T) {
	if len(CheckDefs) != 30 {
		t.Fatalf("检查项目录应有 30 条，实际 %d", len(CheckDefs))
	}
	sum := 0
	ids := map[string]bool{}
	for _, def := range CheckDefs {
		if def.ID == "" || def.Title == "" {
			t.Fatalf("检查项缺少 ID/Title：%#v", def)
		}
		if ids[def.ID] {
			t.Fatalf("检查项 ID 重复：%s", def.ID)
		}
		ids[def.ID] = true
		if def.Weight <= 0 {
			t.Fatalf("%s 权重必须为正，实际 %d", def.ID, def.Weight)
		}
		if def.Suggestion == "" {
			t.Fatalf("%s 缺少修复建议", def.ID)
		}
		if def.Basis == "" {
			t.Fatalf("%s 缺少判定依据说明", def.ID)
		}
		if DimensionNames[def.Dimension] == "" {
			t.Fatalf("%s 的维度未登记名称：%s", def.ID, def.Dimension)
		}
		sum += def.Weight
	}
	if sum != 100 {
		t.Fatalf("权重合计必须为 100，实际 %d", sum)
	}
}

// TestVetoAndManualSets 锁住「哪些是否决项、哪些必须人工判读」。
//
// 这两份集合直接决定等级与可信度：否决项漏登记会让不合格站点拿到 A；
// 人工项漏登记会让机器代判，把「没人看过」伪装成「检查通过」。
// 反向对照：把 G-24 的 Manual 置 false，本测试变红。
func TestVetoAndManualSets(t *testing.T) {
	var veto, manual []string
	for _, def := range CheckDefs {
		if def.Veto {
			veto = append(veto, def.ID)
		}
		if def.Manual {
			manual = append(manual, def.ID)
		}
	}
	wantVeto := []string{"G-01", "G-03", "G-06", "G-11"}
	if !equalStrings(veto, wantVeto) {
		t.Fatalf("否决项应为 %v，实际 %v", wantVeto, veto)
	}
	wantManual := []string{"G-12", "G-19", "G-22", "G-24"}
	if !equalStrings(manual, wantManual) {
		t.Fatalf("人工判读项应为 %v，实际 %v", wantManual, manual)
	}
}

func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// TestManualChecksNeverAutoPass 证明人工判读项在未确认时一定是 unknown。
//
// 反向对照：把 manualResult 里默认分支改成 Pass，本测试变红。
func TestManualChecksNeverAutoPass(t *testing.T) {
	c := &auditContext{opts: Options{}}
	for _, id := range []string{"G-12", "G-19", "G-22", "G-24"} {
		got := c.manualResult(id, "候选证据")
		if got.Status != Unknown {
			t.Fatalf("%s 未人工确认时必须为 unknown，实际 %s", id, got.Status)
		}
		if got.Candidate == "" {
			t.Fatalf("%s 必须给出候选说明", id)
		}
	}

	// 确认后按结论走。
	c.opts.Manual = map[string]string{"G-12": "pass", "G-19": "fail"}
	if got := c.manualResult("G-12", "x"); got.Status != Pass {
		t.Fatalf("G-12 确认通过后应为 pass，实际 %s", got.Status)
	}
	if got := c.manualResult("G-19", "x"); got.Status != Fail {
		t.Fatalf("G-19 确认失败后应为 fail，实际 %s", got.Status)
	}
	// 非法值不能当通过。
	c.opts.Manual = map[string]string{"G-22": "maybe"}
	if got := c.manualResult("G-22", "x"); got.Status != Unknown {
		t.Fatalf("非法确认值必须回落 unknown，实际 %s", got.Status)
	}
}
