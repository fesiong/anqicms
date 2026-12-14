package controller

import (
	"strings"
	"testing"
)

// 访问日志里 Url 的语义历史上就是 referrer，旧详情/统计按它读。
// 新增字段必须各归各位：Referer 显式存来源、Path 存真正请求路径，
// 否则「谁在抓、抓了哪些路径」会显示成「从哪来」，而且旧统计口径也被动过。
func TestLogAccessKeepsLegacyUrlAndAddsObservationFields(t *testing.T) {
	body := readHandlerBody(t, "common.go", "func LogAccess(ctx iris.Context, req *request.LogStatisticRequest, writtenBytes ...int)")

	for _, fragment := range []string{
		"Url:           referer,",
		"Referer:       referer,",
		"Path:          path,",
		"SpiderKind:    spiderKind,",
		"RefererSource: library.GetAIReferrer(referer),",
		"Bytes:         bytesWritten,",
		// 命中页面缓存时 writer 会被换成 ResponseRecorder，只能用 Content-Length 兜底。
		`Header().Get("Content-Length")`,
	} {
		if !strings.Contains(body, fragment) {
			t.Errorf("LogAccess 缺少 %q：\n%s", fragment, body)
		}
	}
	// referrer 不能再写回 req.Path：那是真实路径的入口。
	if strings.Contains(body, "req.Path = refer") {
		t.Error("LogAccess 仍在用 referrer 覆盖 req.Path")
	}
	// 必须保留 ctx.FullRequestURI 兜底，否则前端上报没带 path 时路径会是空串。
	if !strings.Contains(body, "ctx.FullRequestURI()") {
		t.Error("LogAccess 缺少请求路径兜底")
	}
}

// defer 阶段 Iris 还没 Flush，Written() 是 -1。必须在请求入口包计数写入器，
// 否则日志里的 bytes 永远缺失，后台只能看到 0。
func TestSpiderRequestsCountResponseBytes(t *testing.T) {
	body := readHandlerBody(t, "common.go", "func ReRouteContext(ctx iris.Context)")
	for _, fragment := range []string{
		"countedResponseWriter{ResponseWriter: ctx.ResponseWriter()}",
		"ctx.ResetResponseWriter(counter)",
		"LogAccess(ctx, &req, counter.bytes)",
	} {
		if !strings.Contains(body, fragment) {
			t.Errorf("ReRouteContext 缺少 %q", fragment)
		}
	}
}
