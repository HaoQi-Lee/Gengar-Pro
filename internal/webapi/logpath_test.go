// logpath_test.go stdout 运行日志：接线与打点断言。日志写入并发安全缓冲，
// 任务 goroutine 的异步打点用 waitLog 轮询。
package webapi

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"gengar-pro/internal/host"
	"gengar-pro/internal/ui"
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

// TestChatInputLogged：chat input 行含 user/session/text；空白文本不记（与审计一致）。
func TestChatInputLogged(t *testing.T) {
	s, logs := newLoggedServer(t, map[string]string{"alice": "pw1"})
	ck := login(t, s, "alice", "pw1")
	st := s.chatOpen("", "alice")

	w, _ := doJSON(t, s, "POST", "/api/chat", chatBody("帮我看看磁盘", st.id), ck)
	if w.Code != 200 {
		t.Fatalf("chat = %d", w.Code)
	}
	waitLog(t, logs, `msg="chat input" user=alice session=`+st.id)
	out := logs()
	if !strings.Contains(out, "text=帮我看看磁盘") {
		t.Fatalf("缺 text：%s", out)
	}
	n := strings.Count(out, `msg="chat input"`)
	// 空白文本用另一会话提交（首会话的任务会真去调 API、busy 迟迟不复位；
	// 另开会话既避开单任务锁，也不必等 busy）。空白路径在打点之前就 return，
	// 不可能补出一行 chat input，直接数行数即可。
	st2 := s.chatOpen("", "alice")
	w, _ = doJSON(t, s, "POST", "/api/chat", chatBody("   ", st2.id), ck)
	if w.Code != 200 {
		t.Fatalf("blank chat = %d", w.Code)
	}
	if got := strings.Count(logs(), `msg="chat input"`); got != n {
		t.Fatalf("空白文本不应记 chat input：之前 %d 行，之后 %d", n, got)
	}
}

// TestTaskCancelLogged：有活动任务取消 → task cancel 行；无任务取消不记。
func TestTaskCancelLogged(t *testing.T) {
	s, logs := newLoggedServer(t, map[string]string{"alice": "pw1"})
	ck := login(t, s, "alice", "pw1")
	st := s.chatOpen("", "alice")

	doJSON(t, s, "POST", "/api/chat/cancel", `{"session":"`+st.id+`"}`, ck)
	if out := logs(); strings.Contains(out, `msg="task cancel"`) {
		t.Fatalf("无任务 cancel 不应记：%s", out)
	}

	_, cancelFn := context.WithCancel(context.Background())
	defer cancelFn() // vet lostcancel：取消由 handler 触发，此兜底幂等无害
	st.taskMu.Lock()
	st.busy = true
	st.cancel = cancelFn
	st.taskMu.Unlock()

	w, m := doJSON(t, s, "POST", "/api/chat/cancel", `{"session":"`+st.id+`"}`, ck)
	if w.Code != 200 || m["ok"] != true {
		t.Fatalf("cancel busy = %d %v", w.Code, m)
	}
	waitLog(t, logs, `msg="task cancel" user=alice session=`+st.id)
}

// TestConfirmAskLogged：确认决议 → confirm 行（id/approved）；提问回答 → ask answer 行。
func TestConfirmAskLogged(t *testing.T) {
	s, logs := newLoggedServer(t, map[string]string{"alice": "pw1"})
	hostAddr := startHTTP(t, s)
	ck := login(t, s, "alice", "pw1")
	c, read, hello := wsChatOpen(t, hostAddr, ck, 0, "")
	defer c.Close()
	sid := hello.Session
	st := s.chatFor(sid)

	res := make(chan bool, 1)
	go func() {
		res <- st.sink.ConfirmBatch([]ui.ConfirmRequest{{ToolName: "shell", Summary: "rm x"}})
	}()
	var id string
	for i := 0; i < 10 && id == ""; i++ {
		if f := read(); f.T == "confirm" {
			id = f.ID
		}
	}
	if id == "" {
		t.Fatal("未收到 confirm 帧")
	}
	w, m := doJSON(t, s, "POST", "/api/confirm/"+id, `{"approved":true,"session":"`+sid+`"}`, ck)
	if w.Code != 200 || m["ok"] != true {
		t.Fatalf("confirm = %d %v", w.Code, m)
	}
	if !<-res {
		t.Fatal("应批准")
	}
	waitLog(t, logs, `msg=confirm user=alice session=`+sid+` id=`+id+` approved=true`)

	ares := make(chan string, 1)
	go func() {
		a, _ := st.sink.AskUser(json.RawMessage(`{"question":"删除？","options":[{"label":"删除"}]}`))
		ares <- a
	}()
	var aid string
	for i := 0; i < 10 && aid == ""; i++ {
		if f := read(); f.T == "ask" {
			aid = f.ID
		}
	}
	if aid == "" {
		t.Fatal("未收到 ask 帧")
	}
	w, m = doJSON(t, s, "POST", "/api/ask/"+aid, `{"answer":"删除","session":"`+sid+`"}`, ck)
	if w.Code != 200 || m["ok"] != true {
		t.Fatalf("ask = %d %v", w.Code, m)
	}
	if <-ares != "删除" {
		t.Fatal("回答应送达 sink")
	}
	waitLog(t, logs, `msg="ask answer" user=alice session=`+sid+` id=`+aid+` answer=删除`)
}

// TestScopeSetLogged：设定目标 → scope set 行带主机名。
func TestScopeSetLogged(t *testing.T) {
	s, logs := newLoggedServer(t, map[string]string{"alice": "pw1"})
	ck := login(t, s, "alice", "pw1")
	st := s.chatOpen("", "alice")
	w, m := doJSON(t, s, "POST", "/api/hosts", `{"name":"web1","addr":"10.0.0.9","user":"root","authMethod":"password"}`, ck)
	if w.Code != 200 {
		t.Fatalf("create host = %d", w.Code)
	}
	hostID, _ := m["id"].(string)

	w, m = doJSON(t, s, "PUT", "/api/chat/scope", `{"session":"`+st.id+`","hostIds":["`+hostID+`"]}`, ck)
	if w.Code != 200 || m["ok"] != true {
		t.Fatalf("scope = %d %v", w.Code, m)
	}
	waitLog(t, logs, `msg="scope set" user=alice session=`+st.id)
	if out := logs(); !strings.Contains(out, "hosts=web1") {
		t.Fatalf("缺 hosts：%s", out)
	}
}

// TestLoginLogoutLogged：登录成功 INFO、失败 WARN、登出 INFO；密码绝不出现。
// 失败用例用不存在的 bob：一次失败会让该用户名冷却 2s（loginLimit），若用 alice
// 会把紧随其后的成功登录挡成 429。
func TestLoginLogoutLogged(t *testing.T) {
	s, logs := newLoggedServer(t, map[string]string{"alice": "pw1"})

	doJSON(t, s, "POST", "/api/login", `{"username":"bob","password":"wrong"}`, "")
	waitLog(t, logs, `level=WARN msg=login user=bob ok=false`)

	ck := login(t, s, "alice", "pw1")
	waitLog(t, logs, `level=INFO msg=login user=alice ok=true`)

	doJSON(t, s, "POST", "/api/logout", "", ck)
	waitLog(t, logs, `msg=logout user=alice`)

	if out := logs(); strings.Contains(out, "pw1") || strings.Contains(out, "wrong") {
		t.Fatalf("密码出现在日志中：%s", out)
	}
}

// TestTerminalOpenCloseLogged：终端开/关各一行（假终端管理器）。
func TestTerminalOpenCloseLogged(t *testing.T) {
	s, logs := newLoggedServer(t, map[string]string{"alice": "pw1"})
	s.termMgr = newFakeTerm()
	ck := login(t, s, "alice", "pw1")
	w, m := doJSON(t, s, "POST", "/api/hosts", `{"name":"web1","addr":"10.0.0.9","user":"root","authMethod":"password"}`, ck)
	if w.Code != 200 {
		t.Fatalf("create host = %d", w.Code)
	}
	hostID, _ := m["id"].(string)

	w, m = doJSON(t, s, "POST", "/api/hosts/"+hostID+"/term", "", ck)
	if w.Code != 200 {
		t.Fatalf("open = %d", w.Code)
	}
	sessID, _ := m["id"].(string)
	waitLog(t, logs, `msg="terminal open" user=alice host=web1 session=`+sessID)

	w, m = doJSON(t, s, "POST", "/api/term/"+sessID+"/close", "", ck)
	if w.Code != 200 || m["ok"] != true {
		t.Fatalf("close = %d %v", w.Code, m)
	}
	waitLog(t, logs, `msg="terminal close" user=alice session=`+sessID)
}

// TestAccessLog：/api/* 每请求一行（method/path/user/remote/status/dur）；
// 未登录 user=-；/api/health 与非 /api 路径不记。
func TestAccessLog(t *testing.T) {
	s, logs := newLoggedServer(t, map[string]string{"alice": "pw1"})
	ck := login(t, s, "alice", "pw1")

	// 未登录 /api/me → 401，user=-
	req := httptest.NewRequest("GET", "/api/me", nil)
	req.RemoteAddr = "10.0.0.8:1234"
	s.ServeHTTP(httptest.NewRecorder(), req)
	out := waitLog(t, logs, `msg="http request" method=GET path=/api/me user=- remote=10.0.0.8 status=401`)
	if !strings.Contains(out, "dur=") {
		t.Fatalf("缺 dur：%s", out)
	}

	// 登录 → 200，user=alice
	req = httptest.NewRequest("GET", "/api/me", nil)
	req.Header.Set("Cookie", ck)
	s.ServeHTTP(httptest.NewRecorder(), req)
	waitLog(t, logs, `msg="http request" method=GET path=/api/me user=alice`)

	// health 与非 /api 路径不记
	before := logs()
	s.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", "/api/health", nil))
	s.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", "/index.html", nil))
	if after := logs(); after != before {
		t.Fatalf("health / 非 api 路径不应记：\n%s", after[len(before):])
	}
}

// TestAccessLogWSHijack：WS 升级经包装器透传 Hijack 仍成功，断开后记 status=101。
func TestAccessLogWSHijack(t *testing.T) {
	s, logs := newLoggedServer(t, map[string]string{"alice": "pw1"})
	hostAddr := startHTTP(t, s)
	ck := login(t, s, "alice", "pw1")
	c, _, hello := wsChatOpen(t, hostAddr, ck, 0, "")
	if hello.Session == "" {
		t.Fatal("WS 升级后应收到 hello")
	}
	c.Close()
	waitLog(t, logs, `msg="http request" method=GET path=/api/ws/chat user=alice`)
	if !strings.Contains(logs(), "status=101") {
		t.Fatalf("被 Hijack 的连接应记 status=101：\n%s", logs())
	}
}
