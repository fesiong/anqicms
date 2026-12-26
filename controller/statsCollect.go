package controller

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/kataras/iris/v12"
	"kandaoni.com/anqicms/provider"
	"kandaoni.com/anqicms/request"
)

const maxStatCollectBody = 32 << 10
const maxStatCollectEvents = 20

// 1x1 透明 GIF。
var statPixelGIF = []byte{
	0x47, 0x49, 0x46, 0x38, 0x39, 0x61, 0x01, 0x00, 0x01, 0x00,
	0x80, 0x00, 0x00, 0x00, 0x00, 0x00, 0xff, 0xff, 0xff, 0x21,
	0xf9, 0x04, 0x01, 0x00, 0x00, 0x00, 0x00, 0x2c, 0x00, 0x00,
	0x00, 0x00, 0x01, 0x00, 0x01, 0x00, 0x00, 0x02, 0x02, 0x44,
	0x01, 0x00, 0x3b,
}

// statTrackerJS 是运行时第一方 tracker（建议保持小巧、ES5 可运行）。
//
// 关键约束：脚本自身不包含任何渲染期写入的 path / URL / id 字符串，
// 所有页面 URL、来源与 UTM/click ID 都在浏览器运行时从 location / document 读取，
// 因此 CDN 缓存命中时不同访客各自上报自己的真实 URL，不会共用首次回源 URL。
const statTrackerJS = `(function () {
  if (window.__aqStatsLoaded) { return; }
  window.__aqStatsLoaded = true;

  function findScript() {
    if (document.currentScript) { return document.currentScript; }
    var list = document.getElementsByTagName('script');
    for (var i = list.length - 1; i >= 0; i--) {
      var src = list[i].src || '';
      if (src.indexOf('/api/stats/tracker.js') >= 0) { return list[i]; }
    }
    return null;
  }
  var script = findScript();
  var endpoint = (script && script.getAttribute('data-endpoint')) || '/api/stats/collect';
  var pageType = (script && script.getAttribute('data-type')) || '';
  var pageId = parseInt((script && script.getAttribute('data-id')) || '0', 10) || 0;
  var requireConsent = script && script.getAttribute('data-require-consent') === '1';
  var requireCookieConsent = script && script.getAttribute('data-require-cookie-consent') === '1';
  var respectGpc = script && script.getAttribute('data-respect-gpc') === '1';

  function readCookie(name) {
    try {
      var parts = document.cookie ? document.cookie.split('; ') : [];
      for (var i = 0; i < parts.length; i++) {
        var kv = parts[i].split('=');
        if (decodeURIComponent(kv[0]) === name) {
          return decodeURIComponent(kv.slice(1).join('=') || '');
        }
      }
    } catch (e) {}
    return '';
  }
  function writeCookie(name, value, maxAge) {
    try {
      var cookie = name + '=' + encodeURIComponent(value) + '; path=/; max-age=' + maxAge + '; SameSite=Lax';
      if (location.protocol === 'https:') { cookie += '; Secure'; }
      document.cookie = cookie;
    } catch (e) {}
  }
  function genId() {
    try {
      if (window.crypto && window.crypto.getRandomValues) {
        var arr = new Uint8Array(16);
        window.crypto.getRandomValues(arr);
        var hex = '';
        for (var i = 0; i < arr.length; i++) {
          hex += ('0' + arr[i].toString(16)).slice(-2);
        }
        return hex;
      }
    } catch (e) {}
    return 'xxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxx'.replace(/x/g, function () {
      return Math.floor(Math.random() * 16).toString(16);
    });
  }

  var gpc = false;
  try { gpc = !!(navigator.globalPrivacyControl === true); } catch (e) {}
  if (respectGpc && gpc) { return; }

  var consentState = 'granted';
  if (requireConsent) {
    var consent = readCookie('_aq_consent');
    if (consent !== 'granted') {
      if (!requireCookieConsent) { return; }
      consentState = 'cookie_free';
    }
  }

  function currentURL() {
    return String(location.href || '').split('#')[0];
  }
  function viewport() {
    var w = (window.innerWidth || (document.documentElement && document.documentElement.clientWidth) || 0);
    var h = (window.innerHeight || (document.documentElement && document.documentElement.clientHeight) || 0);
    return w + 'x' + h;
  }
  function send(ev) {
    var body = JSON.stringify([ev]);
    try {
      if (navigator.sendBeacon) {
        var blob = new Blob([body], { type: 'application/json' });
        if (navigator.sendBeacon(endpoint, blob)) { return; }
      }
    } catch (e) {}
    try {
      fetch(endpoint, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: body,
        keepalive: true,
        credentials: 'same-origin'
      });
    } catch (e) {}
  }

  var visitorId = '';
  var sessionId = '';
  var pvId = '';
  var pvStart = 0;
  var isNewVisitor = false;
  var currentURLValue = '';
  var pageviewSent = false;
  var leaveSent = false;

  function ensureIds() {
    if (consentState === 'cookie_free') { return; }
    var existing = readCookie('_aq_id');
    if (existing) {
      visitorId = existing;
    } else {
      visitorId = genId();
      writeCookie('_aq_id', visitorId, 31536000);
      isNewVisitor = true;
    }
    var sess = readCookie('_aq_ses');
    if (sess) {
      sessionId = sess;
    } else {
      sessionId = genId();
    }
    // 每次上报刷新 30 分钟会话有效期（Cookie 过期即自然切新会话）。
    writeCookie('_aq_ses', sessionId, 1800);
  }

  function sendPageView() {
    currentURLValue = currentURL();
    isNewVisitor = false;
    ensureIds();
    var isNew = isNewVisitor;
    isNewVisitor = false;
    pvId = genId();
    pvStart = Date.now();
    pageviewSent = true;
    leaveSent = false;
    var ev = {
      event_id: genId(),
      event_name: 'pageview',
      url: currentURLValue,
      referrer: document.referrer || '',
      visitor_id: visitorId,
      session_id: sessionId,
      pv_id: pvId,
      page_type: pageType,
      page_id: pageId,
      event_at: Math.floor(Date.now() / 1000),
      viewport: viewport(),
      consent_state: consentState,
      is_new_visitor: isNew
    };
    send(ev);
  }

  function sendPageLeave() {
    if (!pageviewSent || leaveSent) { return; }
    leaveSent = true;
    var duration = Math.max(0, Date.now() - pvStart);
    send({
      event_id: genId(),
      event_name: 'pageleave',
      url: currentURLValue || currentURL(),
      visitor_id: visitorId,
      session_id: sessionId,
      pv_id: pvId,
      page_type: pageType,
      page_id: pageId,
      duration: duration,
      event_at: Math.floor(Date.now() / 1000),
      consent_state: consentState
    });
  }

  sendPageView();

  document.addEventListener('visibilitychange', function () {
    if (document.visibilityState === 'hidden') { sendPageLeave(); }
  });
  window.addEventListener('pagehide', sendPageLeave, false);

  // 兼容前端站内 SPA 路由切换（无刷新）。
  function onRouteChange() {
    if (currentURL() === currentURLValue) { return; }
    sendPageLeave();
    pageType = '';
    pageId = 0;
    sendPageView();
  }
  try { window.addEventListener('popstate', onRouteChange, false); } catch (e) {}
  try {
    var push = history.pushState;
    if (push) {
      history.pushState = function () {
        var ret = push.apply(this, arguments);
        setTimeout(onRouteChange, 0);
        return ret;
      };
    }
    var replace = history.replaceState;
    if (replace) {
      history.replaceState = function () {
        var ret = replace.apply(this, arguments);
        setTimeout(onRouteChange, 0);
        return ret;
      };
    }
  } catch (e) {}
})();`

// ApiStatsTracker 提供运行时第一方统计脚本。
func ApiStatsTracker(ctx iris.Context) {
	ctx.Header("Content-Type", "application/javascript; charset=utf-8")
	ctx.Header("Cache-Control", "public, max-age=3600")
	ctx.Header("X-Content-Type-Options", "nosniff")
	_, err := ctx.WriteString(statTrackerJS)
	if err != nil {
		return
	}
}

// setStatNoStoreHeaders 所有采集端点都禁止任何层缓存。
func setStatNoStoreHeaders(ctx iris.Context) {
	ctx.Header("Cache-Control", "no-store, no-cache, must-revalidate, max-age=0")
	ctx.Header("Pragma", "no-cache")
	ctx.Header("Expires", "Thu, 01 Jan 1970 00:00:00 GMT")
	ctx.Header("X-Robots-Tag", "noindex, nofollow")
}

func statEventInput(ctx iris.Context, currentSite *provider.Website) provider.StatEventInput {
	siteHost := ""
	if currentSite != nil {
		siteHost = currentSite.Host
		if siteHost == "" && currentSite.System != nil {
			siteHost = currentSite.System.BaseUrl
		}
	}
	if siteHost == "" {
		siteHost = ctx.Host()
	}
	userId := uint(ctx.Values().GetUintDefault("userId", 0))
	return provider.StatEventInput{
		Ip:        provider.ClientIP(ctx, currentSite),
		UserAgent: ctx.GetHeader("User-Agent"),
		SiteHost:  siteHost,
		Now:       time.Now(),
		UserId:    userId,
	}
}

// ApiStatsCollect 接收 tracker 批量 POST 上报的事件。
func ApiStatsCollect(ctx iris.Context) {
	setStatNoStoreHeaders(ctx)
	currentSite := provider.CurrentSite(ctx)
	if currentSite == nil || currentSite.DB == nil {
		ctx.StatusCode(iris.StatusNoContent)
		return
	}
	if !currentSite.GetStatisticSetting().Open {
		ctx.StatusCode(iris.StatusNoContent)
		return
	}

	body, err := ctx.GetBody()
	if err != nil {
		ctx.StatusCode(iris.StatusBadRequest)
		return
	}
	if len(body) > maxStatCollectBody {
		ctx.StatusCode(iris.StatusRequestEntityTooLarge)
		return
	}
	trimmed := bytes.TrimSpace(body)
	if len(trimmed) == 0 {
		ctx.StatusCode(iris.StatusNoContent)
		return
	}

	var events []request.StatCollectEvent
	switch trimmed[0] {
	case '[':
		if err := json.Unmarshal(trimmed, &events); err != nil {
			ctx.StatusCode(iris.StatusBadRequest)
			return
		}
	case '{':
		var wrapper request.StatCollectRequest
		if err := json.Unmarshal(trimmed, &wrapper); err == nil && len(wrapper.Events) > 0 {
			events = wrapper.Events
		} else {
			var single request.StatCollectEvent
			if err := json.Unmarshal(trimmed, &single); err != nil {
				ctx.StatusCode(iris.StatusBadRequest)
				return
			}
			events = []request.StatCollectEvent{single}
		}
	default:
		ctx.StatusCode(iris.StatusBadRequest)
		return
	}
	if len(events) > maxStatCollectEvents {
		events = events[:maxStatCollectEvents]
	}
	if len(events) > 0 {
		currentSite.CollectStatEvents(events, statEventInput(ctx, currentSite))
	}
	ctx.StatusCode(iris.StatusNoContent)
}

// ApiStatsPixel 是无 JS 场景的 1x1 像素兜底，字段语义与 collect 一致。
func ApiStatsPixel(ctx iris.Context) {
	setStatNoStoreHeaders(ctx)
	ctx.Header("Content-Type", "image/gif")
	ctx.Header("Cache-Control", "no-store, no-cache, must-revalidate, max-age=0")
	currentSite := provider.CurrentSite(ctx)
	if currentSite != nil && currentSite.DB != nil && currentSite.GetStatisticSetting().Open {
		rawURL := strings.TrimSpace(ctx.URLParam("url"))
		if rawURL == "" {
			rawURL = strings.TrimSpace(ctx.URLParam("u"))
		}
		if rawURL != "" {
			eventName := strings.TrimSpace(ctx.URLParam("event_name"))
			if eventName == "" {
				eventName = provider.StatEventPageView
			}
			eventID := strings.TrimSpace(ctx.URLParam("event_id"))
			if eventID == "" {
				eventID = fmt.Sprintf("px-%d-%s", time.Now().UnixNano(), provider.StatHostOf(rawURL))
			}
			pageID := ctx.URLParamInt64Default("page_id", 0)
			ev := request.StatCollectEvent{
				EventId:      eventID,
				EventName:    eventName,
				Url:          rawURL,
				Referrer:     firstNonEmpty(ctx.URLParam("referrer"), ctx.URLParam("r")),
				VisitorId:    ctx.URLParam("visitor_id"),
				SessionId:    ctx.URLParam("session_id"),
				PvId:         ctx.URLParam("pv_id"),
				PageId:       uint(pageID),
				PageType:     ctx.URLParam("page_type"),
				EventAt:      time.Now().Unix(),
				ConsentState: ctx.URLParam("consent_state"),
				UtmSource:    ctx.URLParam("utm_source"),
				UtmMedium:    ctx.URLParam("utm_medium"),
				UtmCampaign:  ctx.URLParam("utm_campaign"),
				UtmContent:   ctx.URLParam("utm_content"),
				UtmTerm:      ctx.URLParam("utm_term"),
				Platform:     ctx.URLParam("platform"),
				ClickId:      ctx.URLParam("click_id"),
			}
			currentSite.CollectStatEvents([]request.StatCollectEvent{ev}, statEventInput(ctx, currentSite))
		}
	}
	_, _ = ctx.Write(statPixelGIF)
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

// StatCollectEndpoint 暴露给路由/文档使用的常量。
const (
	StatsTrackerPath = "/api/stats/tracker.js"
	StatsCollectPath = "/api/stats/collect"
	StatsPixelPath   = "/api/stats/pixel.gif"
)
