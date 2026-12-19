package provider

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// 护栏：places 复合索引在 model gorm tag 与 ensurePlaceColumns DDL 两处的
// 索引名与列顺序必须一致；DDL 必须是写死的字面量，不拼接。
//
// 老库升级走 ensurePlaceColumns（information_schema 幂等补建），新库/AutoMigrate
// 走 model tag；两处漂移会导致两条路径建出不同的索引，排查时无从对照。

// placeCompositeIndexes 是本次新增的四个复合索引及其列顺序（权威口径）。
var placeCompositeIndexes = map[string][]string{
	"idx_place_biz_sort":        {"biz_id", "sort", "id"},
	"idx_place_region_sort":     {"region_id", "sort", "id"},
	"idx_place_parent_biz_sort": {"parent_id", "biz_id", "sort", "id"},
	"idx_place_status_pub_sort": {"status", "published_at", "sort", "id"},
}

var placeIndexDDLRe = regexp.MustCompile("ADD INDEX `(\\w+)` \\(([^)]+)\\)")
var placeIndexColRe = regexp.MustCompile("`(\\w+)`")

// ddlIndexColumns 从 DDL 字面量抽取 索引名 → 列顺序。
func ddlIndexColumns(src string) map[string][]string {
	out := map[string][]string{}
	for _, m := range placeIndexDDLRe.FindAllStringSubmatch(src, -1) {
		name := m[1]
		matches := placeIndexColRe.FindAllStringSubmatch(m[2], -1)
		cols := make([]string, 0, len(matches))
		for _, c := range matches {
			cols = append(cols, c[1])
		}
		out[name] = cols
	}
	return out
}

// modelIndexColumns 从 model 源码的 gorm tag 抽取 索引名 → 按 priority 排好的列顺序。
func modelIndexColumns(t *testing.T, src string) map[string][]string {
	t.Helper()
	if !strings.HasPrefix(src, "package ") {
		src = "package model\n" + src
	}
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "place.go", src, 0)
	if err != nil {
		t.Fatalf("解析 model/place.go 失败：%v", err)
	}
	type colPri struct {
		col string
		pri int
	}
	indexes := map[string][]colPri{}

	for _, decl := range f.Decls {
		genDecl, ok := decl.(*ast.GenDecl)
		if !ok {
			continue
		}
		for _, spec := range genDecl.Specs {
			typeSpec, ok := spec.(*ast.TypeSpec)
			if !ok {
				continue
			}
			structType, ok := typeSpec.Type.(*ast.StructType)
			if !ok {
				continue
			}
			for _, field := range structType.Fields.List {
				if field.Tag == nil {
					continue
				}
				tag, err := strconv.Unquote(field.Tag.Value)
				if err != nil {
					continue
				}
				// 源码里 tag 引号可能带反斜杠转义，先归一化成双引号。
				tag = strings.ReplaceAll(tag, "\\\"", "\"")
				// 只取 gorm:"..." 子串（前面还挂着 json:"..."）。
				gormIdx := strings.Index(tag, `gorm:"`)
				if gormIdx < 0 {
					continue
				}
				gormTag := strings.TrimSuffix(tag[gormIdx+len(`gorm:"`):], `"`)
				colName := ""
				for _, part := range strings.Split(gormTag, ";") {
					kv := strings.SplitN(part, ":", 2)
					if len(kv) == 2 && kv[0] == "column" {
						colName = kv[1]
					}
				}
				if colName == "" && len(field.Names) > 0 {
					colName = strings.ToLower(field.Names[0].Name)
				}
				for _, part := range strings.Split(gormTag, ";") {
					kv := strings.SplitN(part, ":", 2)
					if len(kv) != 2 || kv[0] != "index" {
						continue
					}
					seg := strings.Split(kv[1], ",")
					idxName := seg[0]
					pri := 0
					for _, s := range seg[1:] {
						if strings.HasPrefix(s, "priority:") {
							pri, _ = strconv.Atoi(strings.TrimPrefix(s, "priority:"))
						}
					}
					indexes[idxName] = append(indexes[idxName], colPri{col: colName, pri: pri})
				}
			}
		}
	}

	out := map[string][]string{}
	for name, cols := range indexes {
		sort.SliceStable(cols, func(i, j int) bool { return cols[i].pri < cols[j].pri })
		names := make([]string, 0, len(cols))
		for _, c := range cols {
			names = append(names, c.col)
		}
		out[name] = names
	}
	return out
}

func TestPlaceCompositeIndexesMatchModelAndDDL(t *testing.T) {
	modelSrc, err := os.ReadFile(filepath.Join("..", "model", "place.go"))
	if err != nil {
		t.Fatalf("读取 model/place.go 失败：%v", err)
	}
	regionSrc, err := os.ReadFile("geoRegion.go")
	if err != nil {
		t.Fatalf("读取 geoRegion.go 失败：%v", err)
	}

	ddl := ddlIndexColumns(string(regionSrc))
	modelTags := modelIndexColumns(t, string(modelSrc))

	for idxName, wantCols := range placeCompositeIndexes {
		ddlCols, ok := ddl[idxName]
		if !ok {
			t.Errorf("ensurePlaceColumns 缺少复合索引 %s（DDL 必须写死字面量）", idxName)
			continue
		}
		modelCols, ok := modelTags[idxName]
		if !ok {
			t.Errorf("model/place.go 的 gorm tag 缺少索引 %s", idxName)
			continue
		}
		if strings.Join(ddlCols, ",") != strings.Join(wantCols, ",") {
			t.Errorf("索引 %s DDL 列顺序 = %v，期望 %v", idxName, ddlCols, wantCols)
		}
		if strings.Join(modelCols, ",") != strings.Join(wantCols, ",") {
			t.Errorf("索引 %s model tag 列顺序 = %v，期望 %v", idxName, modelCols, wantCols)
		}
		if strings.Join(ddlCols, ",") != strings.Join(modelCols, ",") {
			t.Errorf("索引 %s DDL 与 model tag 列顺序不一致：DDL %v / model %v", idxName, ddlCols, modelCols)
		}
	}

	// 反向对照：合成一组列顺序错位的 DDL 与 model tag，校验比对逻辑确实能抓到漂移。
	badDDL := "ALTER TABLE `places` ADD INDEX `idx_demo` (`sort`, `biz_id`, `id`)"
	badModelTag := "column:biz_id;index:idx_demo,priority:1"
	badModel := "type Place struct { BizId uint `gorm:\"" + badModelTag + "\"` }"
	badDDLCols := ddlIndexColumns(badDDL)
	badModelCols := modelIndexColumns(t, badModel)
	if strings.Join(badDDLCols["idx_demo"], ",") == strings.Join(badModelCols["idx_demo"], ",") {
		t.Fatal("反向对照失效：错位的列顺序被判定为一致")
	}

	// 正向对照：合成一组对齐的标签必须通过比对。
	goodModel := "type Place struct { BizId uint `gorm:\"column:biz_id;index:idx_demo,priority:1\"`; Sort uint `gorm:\"column:sort;index:idx_demo,priority:2\"` }"
	goodModelCols := modelIndexColumns(t, goodModel)
	if strings.Join(goodModelCols["idx_demo"], ",") != "biz_id,sort" {
		t.Fatalf("正向对照失效：解析出的列顺序 = %v", goodModelCols["idx_demo"])
	}
}
