package provider

import (
	"fmt"
	"os"
	"testing"
	"time"

	"kandaoni.com/anqicms/config"
	"kandaoni.com/anqicms/model"
	"kandaoni.com/anqicms/request"
)

func TestStatisticPGIntegration(t *testing.T) {
	if os.Getenv("ANQI_RUN_PG_IT") != "1" {
		t.Skip("set ANQI_RUN_PG_IT=1 to run")
	}
	cfg := config.Server.Mysql
	cfg.Database = fmt.Sprintf("anqi_stat_it_%d", time.Now().UnixNano())
	cfg.Driver = "postgres"
	cfg.SSLMode = "disable"
	cfg.UseDefault = false
	db, err := InitDB(&cfg)
	if err != nil {
		t.Fatalf("init temp db: %v", err)
	}
	defer func() {
		if sqlDB, err := db.DB(); err == nil {
			_ = sqlDB.Close()
		}
		// drop temp database
		adminCfg := cfg
		adminCfg.Database = "postgres"
		adminDB, err := InitDB(&adminCfg)
		if err == nil {
			_ = adminDB.Exec("DROP DATABASE IF EXISTS " + cfg.Database).Error
			if sqlDB, err := adminDB.DB(); err == nil {
				_ = sqlDB.Close()
			}
		}
	}()

	models := []interface{}{&model.StatEvent{}, &model.StatDaily{}, &model.StatPageDaily{}, &model.StatRefDaily{}, &model.StatCampaignDaily{}}
	if n := normalizeModelFieldNullability(db, models); n > 0 {
		t.Logf("normalize nullability: %d", n)
	}
	if n := normalizePGIndexNames(db, models); n > 0 {
		t.Logf("normalize pg index: %d", n)
	}
	if err := db.AutoMigrate(models...); err != nil {
		t.Fatalf("automigrate stat models: %v", err)
	}
	// idempotent re-run
	if err := db.AutoMigrate(models...); err != nil {
		t.Fatalf("automigrate idempotent: %v", err)
	}

	w := &Website{DB: db, Id: 1, System: &config.SystemConfig{Timezone: "Asia/Shanghai"}}
	w.PluginStatistics = &config.PluginStatisticConfig{Open: true, IpMode: config.StatisticIpModeFull, RetentionDays: 1, BotFilter: false}
	w.PluginStatistics.Normalize()

	now := time.Now()
	loc := w.statLocation()
	day := StatDayKey(now, loc)
	base := now.Unix()
	events := []request.StatCollectEvent{
		{EventId: "e1", EventName: "pageview", Url: "https://example.com/a?utm_source=google&gclid=xyz", VisitorId: "v1", SessionId: "s1", EventAt: base - 100, PageType: "archive", PageId: 11},
		{EventId: "e2", EventName: "pageview", Url: "https://example.com/b", Referrer: "https://example.com/a", VisitorId: "v1", SessionId: "s1", EventAt: base - 40},
		{EventId: "e3", EventName: "pageview", Url: "https://example.com/a", Referrer: "https://www.google.com/search?q=x", VisitorId: "v2", SessionId: "s2", EventAt: base - 30},
		{EventId: "e4", EventName: "pageleave", Url: "https://example.com/a", VisitorId: "v2", SessionId: "s2", EventValue: "45", EventAt: base - 5},
	}
	in := StatEventInput{Ip: "203.0.113.9", UserAgent: "Mozilla/5.0 (Macintosh; Intel Mac OS X) Chrome/120", SiteHost: "example.com", Now: now}
	if n := w.CollectStatEvents(events, in); n != 4 {
		t.Fatalf("collect = %d, want 4", n)
	}
	if n := w.CollectStatEvents(events[:1], in); n != 0 {
		t.Fatalf("duplicate collect = %d, want 0", n)
	}

	if err := w.RollupStatRange(day, day); err != nil {
		t.Fatalf("rollup: %v", err)
	}
	ov := w.GetStatOverview(day, day)
	if ov.Summary.Pv != 3 || ov.Summary.Visitors != 2 || ov.Summary.Sessions != 2 {
		t.Fatalf("overview summary = %+v", ov.Summary)
	}
	if ov.Summary.Bounces != 1 {
		t.Fatalf("bounces = %d, want 1", ov.Summary.Bounces)
	}
	if ov.Summary.NewVisitors != 0 {
		t.Fatalf("new visitors = %d", ov.Summary.NewVisitors)
	}
	if len(ov.List) != 1 || ov.List[0].Date == "" {
		t.Fatalf("overview list = %+v", ov.List)
	}

	pages, total := w.GetStatPageReport(day, day, "", "pv", "desc", 1, 20)
	if total != 2 || len(pages) != 2 {
		t.Fatalf("page report total=%d rows=%+v", total, pages)
	}
	if pages[0].UrlPath != "/a" || pages[0].Pv != 2 {
		t.Fatalf("page top = %+v", pages[0])
	}
	if pages[1].UrlPath != "/b" || pages[1].Entries != 0 || pages[1].Exits != 1 || pages[1].DurationSum != 60 {
		t.Fatalf("page second = %+v", pages[1])
	}
	if pages[0].Entries != 2 || pages[0].Exits != 1 || pages[0].Bounces != 1 {
		t.Fatalf("page top entries/exits/bounces = %+v", pages[0])
	}

	src := w.GetStatSourceReport(day, day)
	foundCampaign, foundSearch := false, false
	for _, ch := range src.Channels {
		if ch.Channel == "campaign" && ch.Pv == 1 {
			foundCampaign = true
		}
		if ch.Channel == "search" && ch.Pv == 1 {
			foundSearch = true
		}
	}
	if !foundCampaign || !foundSearch {
		t.Fatalf("channels = %+v", src.Channels)
	}
	camps := w.GetStatCampaignReport(day, day)
	if len(camps) != 1 || camps[0].Platform != "google" || camps[0].Pv != 1 {
		t.Fatalf("campaigns = %+v", camps)
	}
	rt := w.GetStatRealtimeReport(30, 10)
	if rt.Online < 1 || len(rt.Rows) == 0 {
		t.Fatalf("realtime = %+v", rt)
	}
	if rt.Rows[0].Ip != "" && rt.Rows[0].Ip == "203.0.113.9" {
		t.Fatalf("realtime must mask ip, got %s", rt.Rows[0].Ip)
	}

	// cleanup retention: old event removed, recent kept
	old := now.AddDate(0, 0, -10)
	oldEv := &model.StatEvent{EventId: "old1", EventName: "pageview", UrlKey: "k", DayKey: StatDayKey(old, loc), EventAt: old.Unix(), CreatedTime: old.Unix()}
	if err := db.Create(oldEv).Error; err != nil {
		t.Fatalf("create old: %v", err)
	}
	if err := w.CleanupStatEvents(); err != nil {
		t.Fatalf("cleanup: %v", err)
	}
	var remain int64
	db.Model(&model.StatEvent{}).Where("event_id = ?", "old1").Count(&remain)
	if remain != 0 {
		t.Fatalf("old event not cleaned")
	}
	var recent int64
	db.Model(&model.StatEvent{}).Count(&recent)
	if recent != 4 {
		t.Fatalf("recent events = %d, want 4", recent)
	}
}
