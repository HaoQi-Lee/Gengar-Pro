// slog.go observability.Logger 的 log/slog 桥接：把 Agent 事件流按类型映射为 slog
// 记录。webapi 以 agent.WithLogger 注入，经 Logger.With 预绑定 user/session 后，
// 服务端 stdout 即可见「AI 形成的命令」（tool call 行在安全确认之前出现）。
// 只发射对运维有意义的类型：逐 token 的 response、每步的 step_start、与 chat input
// 重复的 user_input、成功的 tool_result（命令输出）均不输出——「只记命令不记结果」。
// 设计：docs/superpowers/specs/2026-12-06-stdout-logging-design.md
package observability

import (
	"context"
	"log/slog"
)

// SlogBridge 把 Event 转为 slog 记录。零值不可用，经 NewSlogBridge 构造。
type SlogBridge struct {
	log *slog.Logger
}

// NewSlogBridge 返回写向 l 的 Logger；l 应已用 With 预绑定 user/session 等上下文。
// l 为 nil 时回落 slog.Default()。
func NewSlogBridge(l *slog.Logger) Logger {
	if l == nil {
		l = slog.Default()
	}
	return SlogBridge{log: l}
}

// Log 按事件类型映射：tool_call→INFO、safety_block→WARN、tool_result(Error≠"")→WARN
// （仅分发失败，无输出正文）、api_error/audit_error→ERROR、run_end→INFO；其余不发射。
func (b SlogBridge) Log(ev Event) {
	ctx := context.Background()
	switch ev.Type {
	case "tool_call":
		b.log.LogAttrs(ctx, slog.LevelInfo, "tool call",
			slog.Int("step", ev.Step), slog.String("tool", ev.ToolName), slog.String("input", string(ev.Input)))
	case "safety_block":
		b.log.LogAttrs(ctx, slog.LevelWarn, "safety block",
			slog.Int("step", ev.Step), slog.String("tool", ev.ToolName), slog.String("input", string(ev.Input)))
	case "tool_result":
		if ev.Error == "" {
			return // 成功的命令结果（含非零退出）不输出
		}
		b.log.LogAttrs(ctx, slog.LevelWarn, "tool error",
			slog.Int("step", ev.Step), slog.String("err", ev.Error))
	case "api_error", "audit_error":
		b.log.LogAttrs(ctx, slog.LevelError, ev.Type,
			slog.Int("step", ev.Step), slog.String("err", ev.Error))
	case "run_end":
		b.log.LogAttrs(ctx, slog.LevelInfo, "run end",
			slog.Int("steps", ev.Step), slog.String("stop_reason", ev.StopReason))
	}
}

// Close 无资源可释放。
func (SlogBridge) Close() error { return nil }
