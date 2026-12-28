package tags

import (
	"strings"
	"testing"

	"github.com/flosch/pongo2/v6"
	"gorm.io/gorm"
	"kandaoni.com/anqicms/config"
	"kandaoni.com/anqicms/library"
	"kandaoni.com/anqicms/model"
	"kandaoni.com/anqicms/provider"
)

// S-12：关联产品分类字段必须在模板里可读。
// - archiveDetail 支持 with name="RelatedCategoryId"（走反射兜底分支）
// - 列表项/对象可直接读取 .RelatedCategoryId（模板引擎按结构体字段名访问）
func TestArchiveRelatedCategoryTemplateExposure(t *testing.T) {
	_ = pongo2.RegisterTag("archiveDetail", TagArchiveDetailParser)

	w := &provider.Website{
		Id:      1,
		DB:      &gorm.DB{},
		Cache:   library.InitTransientCache(),
		Content: &config.ContentConfig{},
	}
	archive := &model.Archive{
		Id:                9,
		Title:             "with-related",
		Link:              "/p/9.html",
		RelatedCategoryId: 42,
	}
	tpl, err := pongo2.FromString(`{% archiveDetail with name="RelatedCategoryId" %}|{{ archive.RelatedCategoryId }}|{% for item in items %}{{ item.RelatedCategoryId }},{% endfor %}`)
	if err != nil {
		t.Fatalf("parse template: %v", err)
	}
	out, err := tpl.Execute(pongo2.Context{
		"website": w,
		"archive": archive,
		"items":   []*model.Archive{archive, &model.Archive{RelatedCategoryId: 7}},
	})
	if err != nil {
		t.Fatalf("execute template: %v", err)
	}
	got := strings.TrimSpace(out)
	if got != "42|42|42,7," {
		t.Fatalf("unexpected render output: %q", got)
	}
}
