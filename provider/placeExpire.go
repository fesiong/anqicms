package provider

import (
	"time"

	"kandaoni.com/anqicms/config"
	"kandaoni.com/anqicms/model"
)

// PlaceState 是分站当前的对外发布状态（R-920）。
type PlaceState int

const (
	PlaceStateNormal PlaceState = iota
	PlaceStateUnpublished
	PlaceStateDisabled
	PlaceStateNoIndex
	PlaceStateGone
)

// placeExpiryDaySeconds 是到期天数换算（按自然日 86400 秒计）。
const placeExpiryDaySeconds = int64(24 * 60 * 60)

// PlacePublishState 返回分站当前的对外状态，判定顺序固定（R-920）：
//
//	PublishedAt==0 → 未发布（404）
//	Status!=1      → 停用（404）
//	ExpireAt>0 且已超过 ExpireAt + ExpiryGone 天   → 410（Gone）
//	ExpireAt>0 且已超过 ExpireAt + ExpiryNoindex 天 → noindex（保留 200）
//	其他 → 正常
//
// 为什么 Gone 判定放在 NoIndex 前面：两个阈值都为 0（R-430 默认值）时，
// 到期后应直接进入最强约束（410），而不是先落入 noindex 永远到不了 Gone。
// 若配置为 noindex=0、gone=7，则到期后先 noindex 7 天再 410。
//
// PlacePage 与 sitemap / llms / 枢纽页共用本函数，禁止各处再写一套到期判断。
func (w *Website) PlacePublishState(place *model.Place, now time.Time) PlaceState {
	if place == nil {
		return PlaceStateUnpublished
	}
	if place.PublishedAt <= 0 {
		return PlaceStateUnpublished
	}
	if place.Status != config.ContentStatusOK {
		return PlaceStateDisabled
	}
	if place.ExpireAt <= 0 {
		return PlaceStateNormal
	}
	if now.IsZero() {
		now = time.Now()
	}
	nowUnix := now.Unix()
	expireUnix := place.ExpireAt

	noindexDays := 0
	goneDays := 0
	if w != nil && w.PluginPlace != nil {
		if w.PluginPlace.ExpiryNoindex > 0 {
			noindexDays = w.PluginPlace.ExpiryNoindex
		}
		if w.PluginPlace.ExpiryGone > 0 {
			goneDays = w.PluginPlace.ExpiryGone
		}
	}
	if nowUnix > expireUnix+int64(goneDays)*placeExpiryDaySeconds {
		return PlaceStateGone
	}
	if nowUnix > expireUnix+int64(noindexDays)*placeExpiryDaySeconds {
		return PlaceStateNoIndex
	}
	return PlaceStateNormal
}
