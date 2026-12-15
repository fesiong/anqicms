package provider

import (
	"strings"
	"testing"
)

// TestInitModelDataWiresRegionLibrary 锁定区域库的初始化接线。
//
// 三件事缺一不可：
// ① 建表（老库不会自动迁移）；
// ② 导入内置种子（否则区域库是空的，没法批量建站）；
// ③ 补齐 places 的站群字段（老库缺列会让分站保存直接报错）。
//
// 这段接线放在 InitModelData 里，是因为 AutoMigrateDB 只在版本变化时跑。
func TestInitModelDataWiresRegionLibrary(t *testing.T) {
	src := readFuncSourceByName(t, "dao.go", "InitModelData")
	for _, must := range []string{
		"ensureGeoRegionTables",
		"ImportRegionSeeds",
		"ensurePlaceColumns",
	} {
		if !strings.Contains(src, must) {
			t.Errorf("InitModelData 没有调用 %s：老库拿不到区域库/站群字段", must)
		}
	}
}

// TestPlaceStationFieldsUseSemicolonNotNullStyle 锁定新增字段的 gorm tag 规范。
//
// 新增字段必须用分号形式（type:varchar(100);not null），
// 不能用历史遗留的空格形式（type:varchar(100) not null）——
// 后者会让 "not null" 被当成 TYPE 的一部分，列类型被写坏。
//
// 做法：从 model/place.go 里挑出带站群语义的字段，逐个检查 tag。
func TestPlaceStationFieldsUseSemicolonNotNullStyle(t *testing.T) {
	src := readTypeSourceByName(t, "../model/place.go", "Place")
	fields := []string{"biz_id", "region_id", "content_version", "published_at", "expire_at", "frozen_at"}
	for _, field := range fields {
		idx := strings.Index(src, "column:"+field)
		if idx < 0 {
			t.Errorf("Place 模型缺少 %s 字段", field)
			continue
		}
		// 取该字段的 tag 片段（到行尾）
		rest := src[idx:]
		end := strings.Index(rest, "\n")
		if end < 0 {
			end = len(rest)
		}
		tag := rest[:end]
		if !strings.Contains(tag, ";not null") {
			t.Errorf("字段 %s 的 gorm tag 必须是分号形式（;not null），实际：%s", field, tag)
		}
		if strings.Contains(tag, " not null;") {
			t.Errorf("字段 %s 用了历史空格形式（ not null;），会把 not null 混进 TYPE：%s", field, tag)
		}
	}
}

// TestPlaceRequestStationFieldsArePointers 锁定站群请求字段的指针化。
//
// 站群字段走 PATCH 语义：不传=保持原值。值类型字段无法区分"没传"和"传了 0"，
// 批量建站场景下会把已有分站的 biz_id 清成 0。
func TestPlaceRequestStationFieldsArePointers(t *testing.T) {
	src := readTypeSourceByName(t, "../request/place.go", "PlaceRequest")
	for _, field := range []string{"BizId", "RegionId", "Level", "Theme", "PublishedAt", "ExpireAt"} {
		idx := strings.Index(src, field)
		if idx < 0 {
			t.Errorf("PlaceRequest 缺少 %s 字段", field)
			continue
		}
		rest := src[idx:]
		end := strings.Index(rest, "\n")
		if end < 0 {
			end = len(rest)
		}
		line := rest[:end]
		if !strings.Contains(line, "*") {
			t.Errorf("字段 %s 必须是指针类型（PATCH 语义）：%s", field, strings.TrimSpace(line))
		}
	}
}
