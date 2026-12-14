package geo

import "testing"

// TestFinalizeNormalizesOnJudgedWeight 锁住「unknown 不进分母」。
//
// 反向对照：把 finalize 里的 `continue`（跳过 unknown）去掉、让 unknown 计入
// 分母，分数会从 100 掉到 50，本测试变红。
func TestFinalizeNormalizesOnJudgedWeight(t *testing.T) {
	results := []CheckResult{
		newResult("G-01", Pass),
		newResult("G-02", Fail),
		newResult("G-12", Unknown),
		newResult("G-24", Unknown),
	}
	report := finalize(results, nil, nil, CheckVersion, "h", "https://x.com", 10)

	// 已判定项：G-01(6,pass=6) + G-02(5,fail=0) => 6/11
	want := round1(6.0 / 11.0 * 100)
	if report.Score != want {
		t.Fatalf("总分 = %v, want %v（unknown 不应进分母）", report.Score, want)
	}
	if report.UnknownCount != 2 {
		t.Fatalf("未判定计数 = %d, want 2", report.UnknownCount)
	}
	if report.Grade == "A" {
		t.Fatal("只有 55 分左右却给了 A")
	}
}

// TestFinalizeVetoForcesF 验证否决项 fail 直接 F。
func TestFinalizeVetoForcesF(t *testing.T) {
	results := make([]CheckResult, 0, len(CheckDefs))
	for _, def := range CheckDefs {
		results = append(results, newResult(def.ID, Pass))
	}
	// 只把一条否决项改 fail，其余全 pass：总分依然很高，但等级必须是 F。
	for i := range results {
		if results[i].ID == "G-11" {
			results[i].Status = Fail
		}
	}
	report := finalize(results, nil, nil, CheckVersion, "h", "https://x.com", 10)
	if report.VetoFailed != 1 {
		t.Fatalf("否决项失败数 = %d, want 1", report.VetoFailed)
	}
	if report.Grade != "F" {
		t.Fatalf("命中否决项时等级必须为 F，实际 %s（score=%v）", report.Grade, report.Score)
	}
	if report.Score < 90 {
		t.Fatalf("总分不应因否决项被改写，实际 %v", report.Score)
	}
}

// TestFinalizeVetoUnknownCapsGrade 验证「否决项没判定」不能拿 A。
// 反向对照：删掉 gradeOf 里的 vetoUnknown 封顶，本测试变红。
func TestFinalizeVetoUnknownCapsGrade(t *testing.T) {
	results := make([]CheckResult, 0, len(CheckDefs))
	for _, def := range CheckDefs {
		results = append(results, newResult(def.ID, Pass))
	}
	for i := range results {
		if results[i].ID == "G-06" {
			results[i].Status = Unknown
		}
	}
	report := finalize(results, nil, nil, CheckVersion, "h", "https://x.com", 10)
	if report.Grade != "B" {
		t.Fatalf("否决项未判定时最高只能 B，实际 %s", report.Grade)
	}
}

// TestGradeThresholds 锁住分档边界，避免调阈值时悄悄改了语义。
func TestGradeThresholds(t *testing.T) {
	cases := []struct {
		score  float64
		veto   int
		vetoUk int
		want   string
	}{
		{90, 0, 0, "A"}, {89.9, 0, 0, "B"}, {80, 0, 0, "B"},
		{79.9, 0, 0, "C"}, {70, 0, 0, "C"}, {69.9, 0, 0, "D"},
		{60, 0, 0, "D"}, {59.9, 0, 0, "E"},
		{100, 1, 0, "F"}, {100, 0, 1, "B"},
	}
	for _, tc := range cases {
		if got := gradeOf(tc.score, tc.veto, tc.vetoUk); got != tc.want {
			t.Errorf("gradeOf(%v,%d,%d) = %s, want %s", tc.score, tc.veto, tc.vetoUk, got, tc.want)
		}
	}
}

// TestDimensionScoresSkipUnknownWeight 验证维度分同样按已判定项归一化。
func TestDimensionScoresSkipUnknownWeight(t *testing.T) {
	results := []CheckResult{
		newResult("G-01", Pass),    // access 6
		newResult("G-06", Unknown), // access 4，未判定
		newResult("G-02", Fail),    // machine 5
	}
	dims := buildDimensionScores(results)
	var access *DimensionScore
	for i := range dims {
		if dims[i].Key == DimAccess {
			access = &dims[i]
		}
	}
	if access == nil {
		t.Fatal("缺少 access 维度")
	}
	if access.Weight != 6 {
		t.Fatalf("access 维度权重应只含已判定项 6，实际 %d", access.Weight)
	}
	if access.Score != 100 {
		t.Fatalf("access 维度分 = %v, want 100", access.Score)
	}
	if access.Unknown != 1 {
		t.Fatalf("access 未判定计数 = %d, want 1", access.Unknown)
	}
}
