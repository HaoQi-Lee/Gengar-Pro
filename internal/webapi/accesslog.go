// accesslog.go 访问日志的状态码包装器。对话/终端 WS 升级依赖 http.Hijacker，
// gorilla 经 Hijack 直写 101 响应、不经 WriteHeader——包装器透传 Hijacker/
// Flusher 并在 Hijack 时置 101，否则 Upgrade 失败。未显式 WriteHeader 的响应按 200 记。
package webapi

import (
	"bufio"
	"net"
	"net/http"
)

type statusWriter struct {
	http.ResponseWriter
	status int // 首次状态码；0 = 尚未写
}

func (w *statusWriter) WriteHeader(code int) {
	if w.status == 0 {
		w.status = code
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *statusWriter) Write(b []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	return w.ResponseWriter.Write(b)
}

// Hijack 透传；底层不支持时返回 ErrNotSupported（与未包装时行为一致）。
func (w *statusWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	h, ok := w.ResponseWriter.(http.Hijacker)
	if !ok {
		return nil, nil, http.ErrNotSupported
	}
	if w.status == 0 {
		w.status = http.StatusSwitchingProtocols
	}
	return h.Hijack()
}

// Flush 透传（WS/SSE 场景底层逐步刷出）。
func (w *statusWriter) Flush() {
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

// Unwrap 供 http.ResponseController 逐层解包到底层 ResponseWriter。
func (w *statusWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }
