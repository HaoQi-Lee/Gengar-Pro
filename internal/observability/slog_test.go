// slog_test.go SlogBridge 桥接测试：各事件类型 是否发射/级别/字段（表驱动，TextHandler 写入缓冲）。
package observability

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"
)

func TestSlogBridgeMapping(t *testing.T) {
	cases := []struct {
		name    string
		ev      Event
		emitted bool
		want    []string
	}{
		{"tool_call → INFO tool call，含 step/tool/input",
			Event{Type: "tool_call", Step: 1, ToolName: "execute_command", Input: json.RawMessage(`{"command":"df -h","hosts":["web-01"]}`)},
			true, []string{`level=INFO msg="tool call"`, `step=1`, `tool=execute_command`, `input="{\"command\":\"df -h\",\"hosts\":[\"web-01\"]}"`}},
		{"safety_block → WARN safety block，含 step/tool/input",
			Event{Type: "safety_block", Step: 2, ToolName: "execute_command", Input: json.RawMessage(`{"command":"rm -rf /tmp/x"}`), SafetyLevel: "risky"},
			true, []string{`level=WARN msg="safety block"`, `step=2`, `tool=execute_command`, `rm -rf /tmp/x`}},
		{"tool_result 带分发错误 → WARN tool error，含 step/err，无输出正文",
			Event{Type: "tool_result", Step: 3, ToolID: "t1", Error: "unknown tool: foo"},
			true, []string{`level=WARN msg="tool error"`, `step=3`, `err="unknown tool: foo"`}},
		{"api_error → ERROR，含 step/err",
			Event{Type: "api_error", Step: 4, Error: "context deadline exceeded"},
			true, []string{`level=ERROR msg=api_error`, `step=4`, `err="context deadline exceeded"`}},
		{"audit_error → ERROR",
			Event{Type: "audit_error", Error: "disk full"},
			true, []string{`level=ERROR msg=audit_error`, `err="disk full"`}},
		{"run_end → INFO，steps/stop_reason",
			Event{Type: "run_end", Step: 2, StopReason: "end_turn"},
			true, []string{`level=INFO msg="run end"`, `steps=2`, `stop_reason=end_turn`}},
		{"tool_result 成功（有 Output 无 Error）→ 不发射",
			Event{Type: "tool_result", Step: 1, ToolID: "t1", Output: "Filesystem ...\n"},
			false, nil},
		{"user_input → 不发射（chat input 已覆盖）", Event{Type: "user_input", Text: "看看磁盘"}, false, nil},
		{"step_start → 不发射", Event{Type: "step_start", Step: 1}, false, nil},
		{"response → 不发射（AI 回复文本）", Event{Type: "response", Step: 1, Text: "好的"}, false, nil},
		{"context_compressed → 不发射", Event{Type: "context_compressed", Step: 5, Output: "100 chars elided"}, false, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var buf bytes.Buffer
			NewSlogBridge(slog.New(slog.NewTextHandler(&buf, nil))).Log(c.ev)
			out := buf.String()
			if !c.emitted {
				if out != "" {
					t.Fatalf("不应发射，实际输出 %q", out)
				}
				return
			}
			for _, w := range c.want {
				if !strings.Contains(out, w) {
					t.Fatalf("输出缺 %q：\n%s", w, out)
				}
			}
		})
	}
}

func TestSlogBridgeContext(t *testing.T) {
	var buf bytes.Buffer
	base := slog.New(slog.NewTextHandler(&buf, nil)).With("user", "alice", "session", "3f9a")
	NewSlogBridge(base).Log(Event{Type: "tool_call", Step: 1, ToolName: "execute_command", Input: json.RawMessage(`{"command":"ls"}`)})
	out := buf.String()
	for _, w := range []string{`user=alice`, `session=3f9a`, `msg="tool call"`} {
		if !strings.Contains(out, w) {
			t.Fatalf("输出缺 %q：\n%s", w, out)
		}
	}
}

func TestSlogBridgeClose(t *testing.T) {
	if err := NewSlogBridge(slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil))).Close(); err != nil {
		t.Fatalf("Close = %v", err)
	}
}
