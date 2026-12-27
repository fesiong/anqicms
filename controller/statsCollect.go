package controller

import (
	"bytes"
	cryptorand "crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	mathrand "math/rand"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/kataras/iris/v12"
	"kandaoni.com/anqicms/provider"
	"kandaoni.com/anqicms/request"
)

// maxStatCollectBody 是单次采集请求的总体积上限（方案：单条 ≤32KB、总量 ≤64KB）。
const maxStatCollectBody = 64 << 10
const maxStatCollectEvents = 20

// 1x1 透明 GIF。
var statPixelGIF = []byte{
	0x47, 0x49, 0x46, 0x38, 0x39, 0x61, 0x01, 0x00, 0x01, 0x00,
	0x80, 0x00, 0x00, 0x00, 0x00, 0x00, 0xff, 0xff, 0xff, 0x21,
	0xf9, 0x04, 0x01, 0x00, 0x00, 0x00, 0x00, 0x2c, 0x00, 0x00,
	0x00, 0x00, 0x01, 0x00, 0x01, 0x00, 0x00, 0x02, 0x02, 0x44,
	0x01, 0x00, 0x3b,
}

// statTrackerJS 是运行时第一方 tracker（保持 ES5、无外部依赖）。
//
// 关键约束：脚本自身不包含任何渲染期写入的 path / URL / id 字符串，
// 所有页面 URL、来源与 UTM/click ID 都在浏览器运行时从 location / document 读取，
// 因此 CDN 缓存命中时不同访客各自上报自己的真实 URL，不会共用首次回源 URL。
//
// 行为要点：
//   - 事件进内存队列，每 7 秒定时 flush；pagehide / visibilitychange(hidden)
//     时入队 pageleave 并立即 flush；单次请求 ≤20 条，超出拆批；失败同会话只重试一次；
//   - window._aq.push([eventName, value?]) 与 window._aq.consent('granted'|'denied')
//     在脚本开头即可用（即使因 GPC/未同意提前退出采集）；
//   - 三种同意模式：requireConsent（仅 granted 采集）、requireCookieConsent
//     （未同意走无 Cookie 口径 consent_state=cookie_free）、默认（直接 granted）。
const statTrackerJS = `(function () {
  if (window.__aqStatsLoaded) { return; }
  window.__aqStatsLoaded = true;

  var trackerPath = '/api/stats/tracker.js';
  function findScript() {
    if (document.currentScript) { return document.currentScript; }
    var list = document.getElementsByTagName('script');
    for (var i = list.length - 1; i >= 0; i--) {
      var src = list[i].src || '';
      if (src.indexOf(trackerPath) >= 0) { return list[i]; }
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
  var consentBannerEnabled = !!script && script.getAttribute('data-consent-banner') === '1';
  var consentBannerText = (script && script.getAttribute('data-consent-banner-text')) || '我们使用匿名访问统计来改进网站体验。';
  // P3 横幅管理：标题/按钮文案/隐私政策链接/位置（全部可选，空则回落极简样式）。
  var consentBannerTitle = (script && script.getAttribute('data-consent-banner-title')) || '';
  var consentBannerAccept = (script && script.getAttribute('data-consent-banner-accept')) || '同意';
  var consentBannerDeny = (script && script.getAttribute('data-consent-banner-deny')) || '拒绝';
  var consentBannerPolicyUrl = (script && script.getAttribute('data-consent-banner-policy-url')) || '';
  var consentBannerPolicyText = (script && script.getAttribute('data-consent-banner-policy-text')) || '隐私政策';
  var consentBannerPosition = (script && script.getAttribute('data-consent-banner-position')) || 'bottom';
  // P3 跨域名：linker 域名列表 + 派生签名 key（非站点密钥）+ cookie Domain 作用域。
  var linkerDomainsRaw = (script && script.getAttribute('data-linker-domains')) || '';
  var linkerKey = (script && script.getAttribute('data-linker-key')) || '';
  var cookieDomain = (script && script.getAttribute('data-cookie-domain')) || '';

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
      // 防御注入：cookie Domain 必须是纯域名字符（与服务端 config.StatValidCookieDomain 同规则），
      // 否则回落 host-only，避免 '; ' 等字符注入额外 cookie 属性。
      if (cookieDomain && /^[a-zA-Z0-9.-]+$/.test(cookieDomain)) { cookie += '; domain=' + cookieDomain; }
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

  // ===== P3 跨域名 linker：出站装饰 _aq_link / 入站校验接管 visitorId =====
  // 签名算法与服务端 statLinkerHash（djb2）一致；key 是派生公开 key，非站点密钥。
  // 与 Go 端按 UTF-8 字节取哈希（而非 UTF-16 码元），保证非 ASCII 入参两端一致。
  function linkerUtf8Bytes(s) {
    try { return unescape(encodeURIComponent(s)); } catch (e) { return s; }
  }
  function linkerHash(key, payload) {
    var h = 5381;
    var s = linkerUtf8Bytes(key + '|' + payload);
    for (var i = 0; i < s.length; i++) {
      h = (((h << 5) + h) + s.charCodeAt(i)) >>> 0;
    }
    return ('00000000' + h.toString(16)).slice(-8);
  }
  function safeDecode(s) {
    try { return decodeURIComponent(s); } catch (e) { return ''; }
  }
  function parseLinkerParam(href) {
    if (!linkerKey) { return ''; }
    var q = '';
    var qi = href.indexOf('?');
    if (qi >= 0) { q = href.slice(qi + 1); }
    var hashPos = q.indexOf('#');
    if (hashPos >= 0) { q = q.slice(0, hashPos); }
    var parts = q.split('&');
    for (var i = 0; i < parts.length; i++) {
      var kv = parts[i].split('=');
      if (safeDecode(kv[0]) === '_aq_link') {
        var token = safeDecode(kv.slice(1).join('=') || '');
        if (!token) { return ''; }
        var tp = token.split('.');
        if (tp.length !== 4 || tp[0] !== 'v1') { return ''; }
        var exp = parseInt(tp[2], 10) || 0;
        if (Date.now() > exp) { return ''; }
        if (linkerHash(linkerKey, tp[1] + '.' + tp[2]) !== tp[3]) { return ''; }
        return tp[1];
      }
    }
    return '';
  }
  function buildLinkerToken(vid) {
    if (!linkerKey || !vid) { return ''; }
    var exp = Date.now() + 300000;
    var payload = vid + '.' + exp;
    return 'v1.' + payload + '.' + linkerHash(linkerKey, payload);
  }
  // 规范化 linker 域名：小写、去前导点、去端口（与 a.hostname 口径一致，不含端口）。
  function normalizeLinkerDomain(raw) {
    var d = String(raw || '').toLowerCase().replace(/^\s+|\s+$/g, '');
    while (d.charAt(0) === '.') { d = d.slice(1); }
    var colon = d.lastIndexOf(':');
    if (colon > 0 && d.indexOf(':') === colon) { d = d.slice(0, colon); }
    return d;
  }
  function hostMatchesLinker(host) {
    host = normalizeLinkerDomain(host);
    if (!host || !linkerDomainsRaw) { return false; }
    var list = linkerDomainsRaw.split(',');
    for (var i = 0; i < list.length; i++) {
      var d = normalizeLinkerDomain(list[i]);
      if (!d) { continue; }
      if (host === d || host.slice(-(d.length + 1)) === '.' + d) { return true; }
    }
    return false;
  }
  function decorateLink(url) {
    if (!linkerKey || !visitorId) { return url; }
    var hashPos = url.indexOf('#');
    var frag = '';
    if (hashPos >= 0) { frag = url.slice(hashPos); url = url.slice(0, hashPos); }
    var token = buildLinkerToken(visitorId);
    if (!token) { return url; }
    return url + (url.indexOf('?') >= 0 ? '&' : '?') + '_aq_link=' + encodeURIComponent(token) + frag;
  }
  function initLinker() {
    if (!linkerKey) { return; }
    // 入站：URL 带合法 _aq_link 时接管 visitorId（跨域拼接身份）。
    var linked = parseLinkerParam(currentURL());
    if (linked && cookieMode) {
      visitorId = linked;
      writeCookie('_aq_id', visitorId, 31536000);
      isNewVisitor = false;
    }
    // 出站：点击到 linker 域名的链接追加 _aq_link（document 级委托，覆盖动态链接）。
    if (linkerDomainsRaw) {
      document.addEventListener('click', function (ev) {
        try {
          var t = ev.target;
          while (t && t.tagName !== 'A') { t = t.parentNode; }
          if (!t || !t.href) { return; }
          var a = document.createElement('a');
          a.href = t.href;
          if (!hostMatchesLinker(a.hostname)) { return; }
          if (a.hostname === location.hostname) { return; }
          t.href = decorateLink(t.href);
        } catch (e) {}
      }, true);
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

  // 同意选择：_aq_consent cookie 存 JSON {"v":1,"state":"...","ts":<ms>}，
  // 读取兼容旧版纯字符串 granted/denied。
  function readConsent() {
    var raw = readCookie('_aq_consent');
    if (!raw) { return ''; }
    raw = String(raw).replace(/^\s+|\s+$/g, '');
    if (raw === 'granted' || raw === 'denied') { return raw; }
    if (raw.charAt(0) === '{') {
      try {
        var obj = JSON.parse(raw);
        if (obj && (obj.state === 'granted' || obj.state === 'denied')) { return obj.state; }
      } catch (e) {}
    }
    return '';
  }
  function writeConsent(state) {
    writeCookie('_aq_consent', JSON.stringify({ v: 1, state: state, ts: Date.now() }), 31536000);
  }

  var gpc = false;
  try { gpc = !!(navigator.globalPrivacyControl === true); } catch (e) {}
  var gpcBlocked = respectGpc && gpc;

  var storedConsent = readConsent();
  var consentState = 'granted';
  var cookieMode = true;
  var collectEnabled = true;
  var visitorId = '';
  var sessionId = '';
  var pvId = '';
  var pvStart = 0;
  var isNewVisitor = false;
  var currentURLValue = '';
  var pageviewSent = false;
  var leaveSent = false;
  var pvConsent = 'granted';
  var pvVisitorId = '';
  var pvSessionId = '';

  // 批量队列：7 秒定时 flush，pagehide/visibilitychange 立即 flush，单次 ≤20 条。
  var queue = [];
  var maxBatch = 20;
  var flushInterval = 7000;
  var flushTimer = null;

  function ensureIds() {
    if (!cookieMode) { return; }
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

  function postBatch(batch, onFail) {
    var body = JSON.stringify(batch);
    try {
      if (navigator.sendBeacon) {
        var blob = new Blob([body], { type: 'application/json' });
        if (navigator.sendBeacon(endpoint, blob)) { return; }
      }
    } catch (e) {}
    try {
      if (window.fetch) {
        fetch(endpoint, {
          method: 'POST',
          headers: { 'Content-Type': 'application/json' },
          body: body,
          keepalive: true,
          credentials: 'same-origin'
        }).catch(function () {
          if (onFail) { onFail(); }
        });
      }
    } catch (e) {}
  }

  // 失败只重试一次（同会话内），再失败丢弃，不跨会话补传。
  function sendWithRetry(batch) {
    postBatch(batch, function () {
      setTimeout(function () { postBatch(batch, null); }, 1000);
    });
  }

  function scheduleFlush() {
    if (flushTimer || !collectEnabled) { return; }
    flushTimer = setTimeout(function () {
      flushTimer = null;
      flush();
    }, flushInterval);
  }

  function flush() {
    if (!collectEnabled) { return; }
    while (queue.length > 0) {
      var batch = queue.splice(0, maxBatch);
      sendWithRetry(batch);
    }
  }

  function flushNow() {
    if (flushTimer) {
      clearTimeout(flushTimer);
      flushTimer = null;
    }
    flush();
  }

  function enqueue(ev) {
    if (!collectEnabled || gpcBlocked) { return; }
    queue.push(ev);
    scheduleFlush();
  }

  function sendPageView() {
    if (!collectEnabled || gpcBlocked) { return; }
    currentURLValue = currentURL();
    if (cookieMode) {
      ensureIds();
    } else {
      visitorId = '';
      sessionId = '';
    }
    var isNew = isNewVisitor;
    isNewVisitor = false;
    pvId = genId();
    pvStart = Date.now();
    pageviewSent = true;
    leaveSent = false;
    pvConsent = consentState;
    pvVisitorId = cookieMode ? visitorId : '';
    pvSessionId = cookieMode ? sessionId : '';
    enqueue({
      event_id: genId(),
      event_name: 'pageview',
      url: currentURLValue,
      referrer: document.referrer || '',
      visitor_id: pvVisitorId,
      session_id: pvSessionId,
      pv_id: pvId,
      page_type: pageType,
      page_id: pageId,
      event_at: Math.floor(Date.now() / 1000),
      viewport: viewport(),
      consent_state: pvConsent,
      is_new_visitor: isNew
    });
  }

  function sendPageLeave() {
    if (!collectEnabled || gpcBlocked || !pageviewSent || leaveSent) { return; }
    leaveSent = true;
    var duration = Math.max(0, Date.now() - pvStart);
    enqueue({
      event_id: genId(),
      event_name: 'pageleave',
      url: currentURLValue || currentURL(),
      visitor_id: pvVisitorId,
      session_id: pvSessionId,
      pv_id: pvId,
      page_type: pageType,
      page_id: pageId,
      duration: duration,
      event_at: Math.floor(Date.now() / 1000),
      consent_state: pvConsent
    });
  }

  function normalizeEventName(raw) {
    var name = String(raw === undefined || raw === null ? '' : raw).replace(/^\s+|\s+$/g, '').toLowerCase();
    if (!name) { return ''; }
    if (name.length > 40) { name = name.slice(0, 40); }
    if (!/^[a-z0-9_-]+$/.test(name)) { return ''; }
    return name;
  }

  function removeBanner() {
    var el = document.getElementById('_aq_consent_banner');
    if (el && el.parentNode) { el.parentNode.removeChild(el); }
  }

  function showBanner() {
    if (!consentBannerEnabled || gpcBlocked || !document.createElement) { return; }
    if (document.getElementById('_aq_consent_banner')) { return; }
    var d = document.createElement('div');
    d.id = '_aq_consent_banner';
    var posCss = consentBannerPosition === 'top' ? 'top:0;' : 'bottom:0;';
    d.style.cssText = 'position:fixed;left:0;right:0;' + posCss + 'z-index:2147483647;background:#222;color:#fff;padding:12px 16px;font-size:14px;line-height:1.5;display:flex;flex-wrap:wrap;align-items:center;';
    var inner = document.createElement('div');
    inner.style.cssText = 'flex:1 1 240px;margin-right:8px;';
    if (consentBannerTitle) {
      var titleEl = document.createElement('div');
      titleEl.style.cssText = 'font-weight:600;margin-bottom:4px;';
      titleEl.textContent = consentBannerTitle;
      inner.appendChild(titleEl);
    }
    var span = document.createElement('span');
    span.textContent = consentBannerText;
    inner.appendChild(span);
    // 仅放行 http(s)/站内绝对路径，拒绝 javascript: 等可执行 scheme（与服务端
    // config.StatValidPolicyURL 同规则；服务端已过滤，此处为第二道防线）。
    var policyUrl = consentBannerPolicyUrl;
    var policyLower = String(policyUrl).toLowerCase();
    var policyOk = policyLower.indexOf('https://') === 0 || policyLower.indexOf('http://') === 0 ||
      (policyUrl.charAt(0) === '/' && policyUrl.charAt(1) !== '/');
    if (policyUrl && policyOk) {
      var policyWrap = document.createElement('span');
      policyWrap.textContent = ' ';
      var policy = document.createElement('a');
      policy.href = policyUrl;
      policy.target = '_blank';
      policy.rel = 'noopener';
      policy.style.cssText = 'color:#8cf;text-decoration:underline;';
      policy.textContent = consentBannerPolicyText;
      policyWrap.appendChild(policy);
      inner.appendChild(policyWrap);
    }
    d.appendChild(inner);
    var no = document.createElement('button');
    no.type = 'button';
    no.textContent = consentBannerDeny;
    no.style.cssText = 'margin:4px 8px 4px 0;padding:4px 12px;cursor:pointer;';
    no.onclick = function () { removeBanner(); applyConsentChoice('denied'); };
    var ok = document.createElement('button');
    ok.type = 'button';
    ok.textContent = consentBannerAccept;
    ok.style.cssText = 'margin:4px 0;padding:4px 12px;cursor:pointer;';
    ok.onclick = function () { removeBanner(); applyConsentChoice('granted'); };
    d.appendChild(no);
    d.appendChild(ok);
    if (document.body) {
      document.body.appendChild(d);
    } else {
      document.addEventListener('DOMContentLoaded', function () {
        if (document.getElementById('_aq_consent_banner')) { return; }
        if (document.body) { document.body.appendChild(d); }
      });
    }
  }

  function applyConsentChoice(state) {
    if (state !== 'granted' && state !== 'denied') { return; }
    writeConsent(state);
    storedConsent = state;
    removeBanner();
    if (gpcBlocked) { return; }
    if (state === 'granted') {
      var switching = !cookieMode;
      consentState = 'granted';
      cookieMode = true;
      collectEnabled = true;
      if (!pageviewSent) {
        sendPageView();
        flushNow();
      } else if (switching) {
        // 同一页面从无 Cookie 口径切到 Cookie 模式：后续事件改用 Cookie 标识。
        ensureIds();
      }
    } else if (requireConsent || !requireCookieConsent) {
      // 显式拒绝：停止后续采集并丢弃未发送队列。
      consentState = 'denied';
      collectEnabled = false;
      cookieMode = false;
      queue.length = 0;
      if (flushTimer) {
        clearTimeout(flushTimer);
        flushTimer = null;
      }
      pvVisitorId = '';
      pvSessionId = '';
    } else {
      // 允许无 Cookie 统计：拒绝后退化为无 Cookie 口径继续计数，但上报真实
      // 拒绝状态（denied），供服务端同意账本留痕并阻止该访客的广告回传。
      consentState = 'denied';
      cookieMode = false;
      collectEnabled = true;
      pvConsent = 'denied';
      pvVisitorId = '';
      pvSessionId = '';
    }
    fillGuestbookHiddenFields();
  }

  // 表单隐藏字段透传（P2）：页面加载即写入 form.guestbook-form，
  // 不依赖 submit 监听（默认模板 reCAPTCHA 分支直接 form.submit()）。
  // consent_state 未 granted 时不落原始 click_id/UTM/落地页，避免未同意前留下可识别参数。
  var aqClickParams = [
    ['gclid', 'google'], ['gbraid', 'google'], ['wbraid', 'google'],
    ['fbclid', 'meta'], ['ttclid', 'tiktok'], ['msclkid', 'microsoft'],
    ['li_fat_id', 'linkedin'], ['bd_vid', 'baidu'], ['qz_gdt', 'tencent'],
    ['gdt_vid', 'tencent'], ['clickid', 'other']
  ];
  var aqUtmParams = ['utm_source', 'utm_medium', 'utm_campaign', 'utm_content', 'utm_term'];
  function setHiddenField(form, name, value, overwrite) {
    var el = form.querySelector('input[type="hidden"][name="' + name + '"]');
    if (!el) {
      el = document.createElement('input');
      el.type = 'hidden';
      el.name = name;
      form.appendChild(el);
    }
    if (overwrite || !el.value) { el.value = value || ''; }
  }
  function fillGuestbookHiddenFields() {
    try {
      var forms = document.querySelectorAll('form.guestbook-form');
      if (!forms || !forms.length) { return; }
      var search = String(location.search || '').split('#')[0];
      if (search.charAt(0) === '?') { search = search.slice(1); }
      var params = {};
      var pairs = search.split('&');
      for (var i = 0; i < pairs.length; i++) {
        var kv = pairs[i].split('=');
        if (!kv[0]) { continue; }
        try {
          params[decodeURIComponent(kv[0].replace(/\+/g, ' '))] = decodeURIComponent((kv[1] || '').replace(/\+/g, ' '));
        } catch (e) {}
      }
      var granted = consentState === 'granted';
      var clickId = '';
      var platform = '';
      if (granted) {
        for (var j = 0; j < aqClickParams.length; j++) {
          if (params[aqClickParams[j][0]]) {
            clickId = params[aqClickParams[j][0]];
            platform = aqClickParams[j][1];
            break;
          }
        }
      }
      for (var k = 0; k < forms.length; k++) {
        setHiddenField(forms[k], '_aq_consent', consentState, true);
        setHiddenField(forms[k], '_aq_click_id', clickId, !granted);
        setHiddenField(forms[k], '_aq_platform', platform, !granted);
        setHiddenField(forms[k], '_aq_landing_url', granted ? currentURL() : '', !granted);
        setHiddenField(forms[k], '_aq_visitor_id', granted && cookieMode ? visitorId : '', !granted);
        setHiddenField(forms[k], '_aq_session_id', granted && cookieMode ? sessionId : '', !granted);
        for (var u = 0; u < aqUtmParams.length; u++) {
          setHiddenField(forms[k], '_aq_' + aqUtmParams[u], granted ? (params[aqUtmParams[u]] || '') : '', !granted);
        }
      }
    } catch (e) {}
  }

  window._aq = window._aq || {};
  window._aq.push = function (arr) {
    if (!arr || !arr.length) { return; }
    var name = normalizeEventName(arr[0]);
    if (!name) { return; }
    if (!collectEnabled || gpcBlocked) { return; }
    var value = '';
    if (arr.length > 1 && arr[1] !== undefined && arr[1] !== null) {
      value = String(arr[1]);
    }
    if (cookieMode) { ensureIds(); }
    enqueue({
      event_id: genId(),
      event_name: name,
      event_value: value,
      url: currentURL(),
      referrer: document.referrer || '',
      visitor_id: cookieMode ? visitorId : '',
      session_id: cookieMode ? sessionId : '',
      pv_id: pvId,
      page_type: pageType,
      page_id: pageId,
      event_at: Math.floor(Date.now() / 1000),
      viewport: viewport(),
      consent_state: consentState
    });
  };
  window._aq.consent = function (state) {
    if (state === undefined || state === null || state === '') {
      return readConsent();
    }
    applyConsentChoice(String(state).toLowerCase());
  };
  // 「排除我的访问」：写/清 _aq_ignore cookie（当前浏览器永久排除，不采集自己）。
  // 当前页面需刷新后生效（页面加载时读取 cookie 决定是否启用采集）。
  window._aq.optout = function (state) {
    var on = state === undefined ? true : !!state;
    if (on) {
      writeCookie('_aq_ignore', '1', 31536000);
    } else {
      writeCookie('_aq_ignore', '', 0);
    }
    return on;
  };

  if (gpcBlocked) {
    // respectGpc 且 GPC 信号为真：完全不采集、不弹横幅；_aq.consent 仍可写。
    collectEnabled = false;
    return;
  }

  if (readCookie('_aq_ignore') === '1') {
    // 当前浏览器已选择排除自身访问：不读不写 _aq_id/_aq_ses，不发任何事件、不弹横幅。
    collectEnabled = false;
    return;
  }

  if (requireConsent) {
    if (storedConsent === 'granted') {
      consentState = 'granted';
      cookieMode = true;
      collectEnabled = true;
    } else {
      // 未取得同意：不读不写 _aq_id/_aq_ses，不产生任何事件。
      consentState = 'cookie_free';
      cookieMode = false;
      collectEnabled = false;
    }
  } else if (requireCookieConsent) {
    if (storedConsent === 'granted') {
      consentState = 'granted';
      cookieMode = true;
      collectEnabled = true;
    } else {
      // 未授权但允许无 Cookie 统计：已显式拒绝的流量带 denied 上报，服务端只记
      // consent_state=denied 的事件（计数退化 cookie_free，供同意账本留痕）。
      consentState = storedConsent === 'denied' ? 'denied' : 'cookie_free';
      cookieMode = false;
      collectEnabled = true;
    }
  } else {
    // 默认不要求同意：尊重曾显式拒绝（storedConsent=denied）的选择，继续停采；
    // 否则按 granted 采集（此时服务端不会写同意账本）。
    if (storedConsent === 'denied') {
      consentState = 'denied';
      cookieMode = false;
      collectEnabled = false;
    } else {
      consentState = 'granted';
      cookieMode = true;
      collectEnabled = true;
    }
  }

  if (cookieMode) {
    ensureIds();
    // P3 跨域：先接管 _aq_link 的 visitorId，再装饰出站链接。
    initLinker();
  }
  if (collectEnabled) {
    sendPageView();
  }
  fillGuestbookHiddenFields();
  // 默认关闭的极简横幅：仅在开启且未记录同意选择（既非 granted 也非已 denied）时显示，
  // 已明确拒绝过不自动重现。
  if (consentBannerEnabled && (requireConsent || requireCookieConsent) &&
      storedConsent !== 'granted' && storedConsent !== 'denied') {
    showBanner();
  }

  document.addEventListener('visibilitychange', function () {
    if (document.visibilityState === 'hidden') {
      sendPageLeave();
      flushNow();
    }
  });
  window.addEventListener('pagehide', function () {
    sendPageLeave();
    flushNow();
  }, false);

  // 兼容前端站内 SPA 路由切换（无刷新）。
  function onRouteChange() {
    if (gpcBlocked || !collectEnabled) { return; }
    if (currentURL() === currentURLValue) { return; }
    sendPageLeave();
    pageType = '';
    pageId = 0;
    sendPageView();
    fillGuestbookHiddenFields();
    flushNow();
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
// 脚本内容不含渲染期请求信息，响应允许 CDN 长缓存；内容变更时通过 ?v= 递增失效。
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
// statIgnoreCookieName 是「排除我的访问」开关 cookie：值为 1 时 tracker 不上报，
// 服务端也丢弃带该 cookie 的采集请求（旧页面缓存、手工调用也受约束）。
const statIgnoreCookieName = "_aq_ignore"

// statCookieOptOut 解析原始 Cookie 头，判断是否带 _aq_ignore=1（精确匹配 cookie 名）。
func statCookieOptOut(cookieHeader string) bool {
	for _, part := range strings.Split(cookieHeader, ";") {
		kv := strings.SplitN(strings.TrimSpace(part), "=", 2)
		if len(kv) != 2 {
			continue
		}
		if strings.TrimSpace(kv[0]) == statIgnoreCookieName && strings.TrimSpace(kv[1]) == "1" {
			return true
		}
	}
	return false
}

func statRequestOptedOut(ctx iris.Context) bool {
	return statCookieOptOut(ctx.GetHeader("Cookie"))
}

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

// statRateLimitRetryAfterSeconds 把等待时长向上取整为 Retry-After 秒数（至少 1）。
func statRateLimitRetryAfterSeconds(d time.Duration) int {
	secs := int((d + time.Second - 1) / time.Second)
	if secs < 1 {
		secs = 1
	}
	return secs
}

// statRequestOriginAllowed 判断采集请求是否来自本站。
//
//   - Sec-Fetch-Site=cross-site 一律拒绝；
//   - Origin 存在时其 hostname（小写去 www、去端口）必须命中本站 host 集合之一；
//   - 无 Origin 的请求放行，由限速兜底。
func statRequestOriginAllowed(origin, secFetchSite string, siteHosts []string) bool {
	if strings.EqualFold(strings.TrimSpace(secFetchSite), "cross-site") {
		return false
	}
	origin = strings.TrimSpace(origin)
	if origin == "" {
		return true
	}
	originHost := provider.StatHostOf(origin)
	if originHost == "" {
		return false
	}
	for _, h := range siteHosts {
		if host := provider.StatHostOf(h); host != "" && host == originHost {
			return true
		}
	}
	return false
}

// statPixelEventName 归一化 pixel.gif 的 event_name。
// 默认不计 pageview（也无 pageleave 语义），返回空串表示忽略该请求；
// 只有显式给出的自定义事件名才记录。
func statPixelEventName(raw string) string {
	name := strings.ToLower(strings.TrimSpace(raw))
	if name == "" || name == provider.StatEventPageView || name == provider.StatEventPageLeave {
		return ""
	}
	return name
}

func statPixelEventID(now time.Time) string {
	return fmt.Sprintf("srv-%d-%s", now.UnixNano(), statPixelRandomHex8())
}

func statPixelRandomHex8() string {
	var buf [4]byte
	if _, err := cryptorand.Read(buf[:]); err == nil {
		return hex.EncodeToString(buf[:])
	}
	const hexChars = "0123456789abcdef"
	var out [8]byte
	r := mathrand.New(mathrand.NewSource(time.Now().UnixNano()))
	for i := range out {
		out[i] = hexChars[r.Intn(len(hexChars))]
	}
	return string(out[:])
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
	// 「排除我的访问」：带 _aq_ignore=1 的请求不入库，也不消耗限速额度。
	if statRequestOptedOut(ctx) {
		ctx.StatusCode(iris.StatusNoContent)
		return
	}
	// 专用限速按「站点 + 客户端 IP」与站点级全局上限计数，在读体与入库前拦截。
	if allowed, retryAfter := provider.AllowStatCollect(currentSite.Id, provider.ClientIP(ctx, currentSite)); !allowed {
		ctx.Header("Retry-After", strconv.Itoa(statRateLimitRetryAfterSeconds(retryAfter)))
		ctx.StatusCode(iris.StatusTooManyRequests)
		return
	}

	// 同源校验（读体前）：跨站 Origin / Sec-Fetch-Site=cross-site 直接 403。
	siteHosts := make([]string, 0, 3)
	if currentSite.Host != "" {
		siteHosts = append(siteHosts, currentSite.Host)
	}
	if currentSite.System != nil && currentSite.System.BaseUrl != "" {
		siteHosts = append(siteHosts, currentSite.System.BaseUrl)
	}
	if host := ctx.Host(); host != "" {
		siteHosts = append(siteHosts, host)
	}
	if !statRequestOriginAllowed(ctx.GetHeader("Origin"), ctx.GetHeader("Sec-Fetch-Site"), siteHosts) {
		ctx.StatusCode(iris.StatusForbidden)
		return
	}

	// 体积上限读体前生效：Content-Length 先拒绝，再由 MaxBytesReader 兜住 chunked/伪造长度。
	if ctx.Request().ContentLength > maxStatCollectBody {
		ctx.StatusCode(iris.StatusRequestEntityTooLarge)
		return
	}
	ctx.SetMaxRequestBodySize(maxStatCollectBody)
	body, err := ctx.GetBody()
	if err != nil {
		var maxBytesErr *http.MaxBytesError
		if errors.As(err, &maxBytesErr) || strings.Contains(strings.ToLower(err.Error()), "too large") {
			ctx.StatusCode(iris.StatusRequestEntityTooLarge)
			return
		}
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
// 默认只计显式自定义事件，不再默认计 pageview。
func ApiStatsPixel(ctx iris.Context) {
	setStatNoStoreHeaders(ctx)
	ctx.Header("Content-Type", "image/gif")
	ctx.Header("Cache-Control", "no-store, no-cache, must-revalidate, max-age=0")
	currentSite := provider.CurrentSite(ctx)
	// 超限时仍返回 1x1 GIF（不暴露限速状态给页面），只跳过记录。
	if currentSite != nil && currentSite.DB != nil && currentSite.GetStatisticSetting().Open && !statRequestOptedOut(ctx) {
		if allowed, _ := provider.AllowStatCollect(currentSite.Id, provider.ClientIP(ctx, currentSite)); allowed {
			eventName := statPixelEventName(ctx.URLParam("event_name"))
			rawURL := strings.TrimSpace(ctx.URLParam("url"))
			if rawURL == "" {
				rawURL = strings.TrimSpace(ctx.URLParam("u"))
			}
			if eventName != "" && rawURL != "" {
				eventID := strings.TrimSpace(ctx.URLParam("event_id"))
				if eventID == "" {
					eventID = statPixelEventID(time.Now())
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
