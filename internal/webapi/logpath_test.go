// logpath_test.go stdout 运行日志：接线与打点断言。日志写入并发安全缓冲，
// 任务 goroutine 的异步打点用 waitLog 轮询。
package webapi

import (
	"bytes"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"gengar-pro/internal/host"
)

// syncBuf 并发安全的日志缓冲：slog handler 持锁写，但读侧 String 会与任务
// goroutine 的写并发，自己加锁。
type syncBuf struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuf) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuf) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

// newLoggedServer 建日志写入缓冲的测试 Server；返回读当前日志文本的函数。
func newLoggedServer(t *testing.T, users map[string]string) (*Server, func() string) {
	t.Helper()
	buf := &syncBuf{}
	s := newServerWithLog(t, users, host.MemoryStore{}, slog.New(slog.NewTextHandler(buf, nil)))
	return s, buf.String
}

// waitLog 轮询等待日志含 sub（最长 ~2s）；超时 Fatal 并附全文。
func waitLog(t *testing.T, logs func() string, sub string) string {
	t.Helper()
	for i := 0; i < 200; i++ {
		if out := logs(); strings.Contains(out, sub) {
			return out
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("日志未出现 %q：\n%s", sub, logs())
	return ""
}

func TestNewLoggerInjection(t *testing.T) {
	s, logs := newLoggedServer(t, nil)
	s.log.Info("probe")
	if out := logs(); !strings.Contains(out, "msg=probe") {
		t.Fatalf("注入的 logger 未被使用：%q", out)
	}
	if New(s.core, nil, nil, nil).log != slog.Default() {
		t.Fatal("log 为 nil 应回落 slog.Default()")
	}
}
