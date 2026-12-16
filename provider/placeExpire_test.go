package provider

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"kandaoni.com/anqicms/config"
	"kandaoni.com/anqicms/library"
	"kandaoni.com/anqicms/model"
	"kandaoni.com/anqicms/request"
)

// B15 护栏：分站到期状态机（R-920）与冻结确认级警告（R-940）。

func newExpireTestWebsite(noindexDays, goneDays int) *Website {
	return &Website{
		PluginPlace: &config.PluginPlaceConfig{
			Open:          true,
			SubsiteLLMs:   true,
			ExpiryNoindex: noindexDays,
			ExpiryGone:    goneDays,
		},
	}
}

// TestPlacePublishStateMachine 锁定三态演进与判定顺序：
// 未发布/停用 → 404；到期后在 ExpiryNoindex/ExpiryGone 窗口内进 noindex，过窗进 410。
func TestPlacePublishStateMachine(t *testing.T) {
	const day = int64(24 * 60 * 60)
	now := time.Unix(1_800_000_000, 0)
	published := now.Unix() - 100*day

	place := func(publishedAt, expireAt int64, status uint) *model.Place {
		return &model.Place{
			Status:      status,
			PublishedAt: publishedAt,
			ExpireAt:    expireAt,
		}
	}

	cases := []struct {
		name  string
		site  *Website
		place *model.Place
		want  PlaceState
	}{
		{"nil 分站按未发布", newExpireTestWebsite(7, 14), nil, PlaceStateUnpublished},
		{"未发布（PublishedAt=0）优先于停用", newExpireTestWebsite(7, 14), place(0, 0, 0), PlaceStateUnpublished},
		{"停用（Status!=1）", newExpireTestWebsite(7, 14), place(published, 0, 0), PlaceStateDisabled},
		{"未设到期时间", newExpireTestWebsite(7, 14), place(published, 0, config.ContentStatusOK), PlaceStateNormal},
		{"未到期", newExpireTestWebsite(7, 14), place(published, now.Unix()+day, config.ContentStatusOK), PlaceStateNormal},
		{"到期 8 天进入 noindex", newExpireTestWebsite(7, 14), place(published, now.Unix()-8*day, config.ContentStatusOK), PlaceStateNoIndex},
		{"未过 noindex 窗口（到期 1 天内）仍正常", newExpireTestWebsite(7, 14), place(published, now.Unix()-day, config.ContentStatusOK), PlaceStateNormal},
		{"过 gone 窗口进入 410", newExpireTestWebsite(7, 14), place(published, now.Unix()-15*day, config.ContentStatusOK), PlaceStateGone},
		{"恰好 noindex 边界仍正常", newExpireTestWebsite(7, 14), place(published, now.Unix()-7*day, config.ContentStatusOK), PlaceStateNormal},
		{"恰好 gone 边界仍 noindex", newExpireTestWebsite(7, 14), place(published, now.Unix()-14*day, config.ContentStatusOK), PlaceStateNoIndex},
		{"超过 gone 边界 1 秒即 410", newExpireTestWebsite(7, 14), place(published, now.Unix()-14*day-1, config.ContentStatusOK), PlaceStateGone},
		{"默认 0/0 到期直接 410", newExpireTestWebsite(0, 0), place(published, now.Unix()-1, config.ContentStatusOK), PlaceStateGone},
		{"noindex=0 gone=7 到期先 noindex", newExpireTestWebsite(0, 7), place(published, now.Unix()-day, config.ContentStatusOK), PlaceStateNoIndex},
		{"noindex=0 gone=7 过窗 410", newExpireTestWebsite(0, 7), place(published, now.Unix()-8*day, config.ContentStatusOK), PlaceStateGone},
		{"负数配置按 0 处理", newExpireTestWebsite(-5, -5), place(published, now.Unix()-1, config.ContentStatusOK), PlaceStateGone},
		{"配置缺失按 0/0 处理", &Website{}, place(published, now.Unix()-1, config.ContentStatusOK), PlaceStateGone},
		{"停用优先于过期判定", newExpireTestWebsite(0, 0), place(published, now.Unix()-15*day, 0), PlaceStateDisabled},
	}

	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.site.PlacePublishState(tt.place, now); got != tt.want {
				t.Fatalf("PlacePublishState = %v, want %v", got, tt.want)
			}
		})
	}
}

// TestPlaceExpireExcludesGoneFromSurfaces 锁定 R-920 的出口联动：
// Gone 从 sitemap / 枢纽页 / llms.txt 移除；NoIndex 仍保留 200 所以三处都保留。
func TestPlaceExpireExcludesGoneFromSurfaces(t *testing.T) {
	env := newPlaceSiblingsTestEnv(t, 2)
	w := env.w
	w.PluginPlace.SubsiteLLMs = true
	w.PluginPlace.ExpiryNoindex = 7
	w.PluginPlace.ExpiryGone = 14

	now := time.Now().Unix()
	const day = int64(24 * 60 * 60)
	updates := []struct {
		id       uint
		expireAt int64
	}{
		{env.city.Id, now + 30*day},         // 正常
		{env.districts[0].Id, now - 8*day},  // 到期 8 天：noindex 窗口（7~14 天）
		{env.districts[1].Id, now - 15*day}, // 到期 15 天：Gone
	}
	for _, u := range updates {
		if err := w.DB.Model(&model.Place{}).Where("`id` = ?", u.id).UpdateColumn("expire_at", u.expireAt).Error; err != nil {
			t.Fatalf("更新分站 %d 到期时间失败：%v", u.id, err)
		}
	}
	w.DeleteCachePlaces()

	// 先确认状态机本身判对了三个分站，避免下面的过滤断言因前置状态错误而空转。
	checkState := func(id uint, want PlaceState) {
		t.Helper()
		p := reloadPlaceForTest(t, w, id)
		if got := w.PlacePublishState(p, time.Now()); got != want {
			t.Fatalf("分站 %d 状态 = %v, want %v", id, got, want)
		}
	}
	checkState(env.city.Id, PlaceStateNormal)
	checkState(env.districts[0].Id, PlaceStateNoIndex)
	checkState(env.districts[1].Id, PlaceStateGone)

	// sitemap
	sitemapPlaces, err := w.placeSitemapPlaces()
	if err != nil {
		t.Fatalf("placeSitemapPlaces 失败：%v", err)
	}
	sitemapIDs := make(map[uint]bool, len(sitemapPlaces))
	for _, p := range sitemapPlaces {
		sitemapIDs[p.Id] = true
	}
	if !sitemapIDs[env.city.Id] || !sitemapIDs[env.districts[0].Id] {
		t.Errorf("sitemap 应保留正常与 noindex 分站，实际 %v", sitemapIDs)
	}
	if sitemapIDs[env.districts[1].Id] {
		t.Errorf("sitemap 不应包含 Gone（410）分站 %d", env.districts[1].Id)
	}

	// 枢纽页
	hub := w.PlaceHubPlaces()
	hubIDs := make(map[uint]bool, len(hub))
	for _, p := range hub {
		hubIDs[p.Id] = true
	}
	if !hubIDs[env.city.Id] || !hubIDs[env.districts[0].Id] {
		t.Errorf("枢纽页应保留正常与 noindex 分站，实际 %v", hubIDs)
	}
	if hubIDs[env.districts[1].Id] {
		t.Errorf("枢纽页不应包含 Gone（410）分站 %d", env.districts[1].Id)
	}

	// llms.txt
	normalPlace := reloadPlaceForTest(t, w, env.city.Id)
	noindexPlace := reloadPlaceForTest(t, w, env.districts[0].Id)
	gonePlace := reloadPlaceForTest(t, w, env.districts[1].Id)
	if !w.placeLlmsEnabled(normalPlace) {
		t.Error("正常分站应生成 llms.txt")
	}
	if !w.placeLlmsEnabled(noindexPlace) {
		t.Error("noindex 分站仍保留 200，应继续生成 llms.txt")
	}
	if w.placeLlmsEnabled(gonePlace) {
		t.Error("Gone（410）分站不应再生成 llms.txt")
	}
	// 未发布 / 停用同样不生成；无到期时间的正常分站不受影响（正向对照）。
	unpublished := *normalPlace
	unpublished.PublishedAt = 0
	if w.placeLlmsEnabled(&unpublished) {
		t.Error("未发布分站不应生成 llms.txt")
	}
	disabled := *normalPlace
	disabled.Status = 0
	if w.placeLlmsEnabled(&disabled) {
		t.Error("停用分站不应生成 llms.txt")
	}
	noExpire := *normalPlace
	noExpire.ExpireAt = 0
	if !w.placeLlmsEnabled(&noExpire) {
		t.Error("未设到期时间的正常分站不应被误判")
	}
}

// TestSavePlaceFrozenContentWarning 锁定 R-940：
// 冻结分站改 TDK/正文时不阻断，但返回确认级警告并照常推进 ContentVersion；
// 改非内容字段或未冻结分站不产生警告。
func TestSavePlaceFrozenContentWarning(t *testing.T) {
	w := newZeroValueTestSite(t)
	oldCache := w.CachePath
	oldHtml := w.PluginHtmlCache
	oldPlace := w.PluginPlace
	w.CachePath = t.TempDir() + string(filepath.Separator)
	w.PluginHtmlCache = &config.PluginHtmlCache{Open: false}
	w.PluginPlace = &config.PluginPlaceConfig{Open: true, UrlType: config.PlaceUrlTypeDirectory}
	t.Cleanup(func() {
		w.CachePath = oldCache
		w.PluginHtmlCache = oldHtml
		w.PluginPlace = oldPlace
	})

	suffix := time.Now().UnixNano()
	title := fmt.Sprintf("冻结警告测试-%d", suffix)
	created, err := w.SavePlace(&request.PlaceRequest{
		Title:   library.Ptr(title),
		Content: library.Ptr("初始正文"),
		Status:  library.Ptr(uint(config.ContentStatusOK)),
	})
	if err != nil {
		t.Skipf("测试库无 places 表或写入失败，跳过：%v", err)
	}
	t.Cleanup(func() {
		_ = w.DB.Unscoped().Where("`id` = ?", created.Id).Delete(&model.Place{}).Error
		w.DeleteCachePlaces()
	})
	if len(created.Warnings) != 0 {
		t.Fatalf("未冻结分站不应产生警告：%v", created.Warnings)
	}

	versionOf := func() int64 {
		t.Helper()
		var p model.Place
		if err := w.DB.Where("`id` = ?", created.Id).Take(&p).Error; err != nil {
			t.Fatalf("重查分站失败：%v", err)
		}
		return p.ContentVersion
	}
	freeze := func(frozen bool) {
		t.Helper()
		v := int64(0)
		if frozen {
			v = time.Now().Unix()
		}
		if err := w.DB.Model(&model.Place{}).Where("`id` = ?", created.Id).
			UpdateColumn("frozen_at", v).Error; err != nil {
			t.Fatalf("更新 frozen_at 失败：%v", err)
		}
	}
	baseVersion := versionOf()
	freeze(true)

	// 冻结后改标题（TDK）：不阻断、有警告、版本 +1。
	saved, err := w.SavePlace(&request.PlaceRequest{
		Id:      created.Id,
		Title:   library.Ptr(title + "-纠错"),
		Partial: true,
	})
	if err != nil {
		t.Fatalf("冻结分站纠错修改不应被阻断：%v", err)
	}
	if len(saved.Warnings) == 0 || !strings.Contains(strings.Join(saved.Warnings, "；"), "冻结") {
		t.Fatalf("冻结分站改 TDK 应返回冻结警告，实际 %v", saved.Warnings)
	}
	if got := versionOf(); got != baseVersion+1 {
		t.Errorf("冻结分站改 TDK 仍应推进版本：%d → %d", baseVersion, got)
	}
	if saved.ContentVersion != baseVersion+1 {
		t.Errorf("返回值 ContentVersion = %d, want %d", saved.ContentVersion, baseVersion+1)
	}

	// 冻结后只改排序：非内容字段，无警告、版本不变。
	saved, err = w.SavePlace(&request.PlaceRequest{
		Id:      created.Id,
		Sort:    library.Ptr(uint(9)),
		Partial: true,
	})
	if err != nil {
		t.Fatalf("冻结分站改排序失败：%v", err)
	}
	if len(saved.Warnings) != 0 {
		t.Errorf("冻结分站只改排序不应产生警告：%v", saved.Warnings)
	}
	if got := versionOf(); got != baseVersion+1 {
		t.Errorf("只改排序不应推进版本：%d → %d", baseVersion+1, got)
	}

	// 冻结后改正文：有警告、版本再 +1。
	saved, err = w.SavePlace(&request.PlaceRequest{
		Id:      created.Id,
		Content: library.Ptr("纠错后的正文"),
		Partial: true,
	})
	if err != nil {
		t.Fatalf("冻结分站改正文失败：%v", err)
	}
	if len(saved.Warnings) == 0 {
		t.Fatal("冻结分站改正文应返回冻结警告")
	}
	if got := versionOf(); got != baseVersion+2 {
		t.Errorf("冻结分站改正文应推进版本：%d → %d", baseVersion+2, got)
	}

	// 解除冻结后改 TDK：无警告、版本照常推进。
	freeze(false)
	saved, err = w.SavePlace(&request.PlaceRequest{
		Id:      created.Id,
		Title:   library.Ptr(title + "-解冻后"),
		Partial: true,
	})
	if err != nil {
		t.Fatalf("解冻后保存失败：%v", err)
	}
	if len(saved.Warnings) != 0 {
		t.Errorf("未冻结分站改 TDK 不应产生警告：%v", saved.Warnings)
	}
	if got := versionOf(); got != baseVersion+3 {
		t.Errorf("解冻后改 TDK 版本 = %d, want %d", got, baseVersion+3)
	}
}
