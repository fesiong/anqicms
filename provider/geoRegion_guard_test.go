package provider

import (
	"go/ast"
	"go/parser"
	"go/token"
	"strings"
	"testing"
)

// TestInitModelDataWiresRegionLibrary 锁定区域库的数据初始化接线。
//
// 建表/补列由 AutoMigrateDB 负责（GeoRegion / GeoBusiness / Place 都在迁移清单里），
// InitModelData 只保留数据初始化：导入内置种子、回填种子坐标。
func TestInitModelDataWiresRegionLibrary(t *testing.T) {
	src := readFuncSourceByName(t, "dao.go", "InitModelData")
	for _, must := range []string{
		"ImportRegionSeeds",
		"BackfillRegionSeedCoordinates",
	} {
		if !strings.Contains(src, must) {
			t.Errorf("InitModelData 没有调用 %s：区域库种子/坐标回填丢失", must)
		}
	}
	models := autoMigrateModels(t)
	for _, modelName := range []string{"GeoRegion", "GeoBusiness", "Place"} {
		if !models[modelName] {
			t.Errorf("%s 未注册到 AutoMigrateDB 的 models 清单：新装/升级建不出区域库或分站表", modelName)
		}
	}
	if !models["Admin"] {
		t.Fatal("反向对照失败：Admin 未在解析结果中，模型清单提取逻辑失效")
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

// TestGeoRegionSQLIsNotConcatenated 锁定 DDL 不得用字符串拼接后交给 Exec（防 SQL 注入告警回潮）。
//
// ensurePlaceColumns 的列/索引 DDL 必须是完整字面量；一旦写成
// "ALTER TABLE ... " + col.name + ... 这类拼接，哪怕来源是内部常量，
// 也会被静态扫描判为 SQL 注入。这里的护栏直接看 AST 的 Exec 调用参数。
func TestGeoRegionSQLIsNotConcatenated(t *testing.T) {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "geoRegion.go", nil, 0)
	if err != nil {
		t.Fatalf("解析 geoRegion.go 失败：%v", err)
	}
	execCalls := 0
	ast.Inspect(file, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok || len(call.Args) == 0 {
			return true
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok || sel.Sel.Name != "Exec" {
			return true
		}
		execCalls++
		ast.Inspect(call.Args[0], func(arg ast.Node) bool {
			if bin, ok := arg.(*ast.BinaryExpr); ok && bin.Op == token.ADD {
				t.Errorf("geoRegion.go 第 %d 行：Exec 的 SQL 不得用字符串拼接构造，请写成完整字面量", fset.Position(bin.Pos()).Line)
			}
			return true
		})
		return true
	})
	if execCalls == 0 {
		t.Fatal("geoRegion.go 里找不到 Exec 调用：断言目标消失，护栏失效")
	}
}

// TestGeoRegionCoordinateFieldsUseSemicolonNotNullStyle 锁定区域库新增坐标列的 gorm tag 规范。
func TestGeoRegionCoordinateFieldsUseSemicolonNotNullStyle(t *testing.T) {
	src := readTypeSourceByName(t, "../model/geoRegion.go", "GeoRegion")
	for _, field := range []string{"latitude", "longitude", "timezone"} {
		idx := strings.Index(src, "column:"+field)
		if idx < 0 {
			t.Errorf("GeoRegion 模型缺少 %s 字段", field)
			continue
		}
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

// TestGeoRegionRequestCoordinateFieldsArePointers 锁定区域坐标请求字段的 PATCH 语义。
func TestGeoRegionRequestCoordinateFieldsArePointers(t *testing.T) {
	src := readTypeSourceByName(t, "../request/geoRegion.go", "GeoRegionRequest")
	for _, field := range []string{"Latitude", "Longitude", "Timezone"} {
		idx := strings.Index(src, field)
		if idx < 0 {
			t.Errorf("GeoRegionRequest 缺少 %s 字段", field)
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

// TestEnsureGeoRegionTablesAlsoEnsuresColumns 锁定老库补列接线。
// ensureGeoRegionTables 在表已存在时会 continue，若不显式调用 ensureGeoRegionColumns，
// 老库永远拿不到坐标列。
func TestEnsureGeoRegionTablesAlsoEnsuresColumns(t *testing.T) {
	src := readFuncSourceByName(t, "geoRegion.go", "ensureGeoRegionTables")
	if !strings.Contains(src, "ensureGeoRegionColumns()") {
		t.Error("ensureGeoRegionTables 必须调用 ensureGeoRegionColumns，否则老库缺坐标列")
	}
	cols := readFuncSourceByName(t, "geoRegion.go", "ensureGeoRegionColumns")
	for _, col := range []string{"`latitude`", "`longitude`", "`timezone`"} {
		if !strings.Contains(cols, col) {
			t.Errorf("ensureGeoRegionColumns 缺少列 %s 的补列 DDL", col)
		}
	}
}
