---
psy_kind: factual
psy_version: 1
package: internal/observability
---

# internal/observability

## 概述

`internal/observability` 包为 Gengar 项目提供 Agent 执行事件的结构化日志能力：定义统一的 `Logger` 接口和 `Event` 数据结构，四种实现分别服务于不同场景——空操作（生产丢弃）、内存（单元测试）、JSONL 文件（E2E 测试运行）、`log/slog` 桥接（Web 服务把 Agent 事件落到 stdout 运行日志，2026-12-06 起）。

## 文件

- `e2elog.go` — 定义核心类型 Event、Logger 接口及三种实现（Noop、MemoryLogger、FileLogger）
- `e2elog_test.go` — 针对三种日志器的单元测试，覆盖基本功能、JSONL 格式及并发安全性
- `slog.go` — `SlogBridge`：把 Event 按类型映射为 `log/slog` 记录（webapi 经 `agent.WithLogger` 注入，`Logger.With` 预绑定 user/session）
- `slog_test.go` — 桥接映射表驱动测试（各事件类型 是否发射/级别/字段）与 `With` 上下文属性

## API

### 类型

- **`Event`** — 结构化事件（时间戳、事件类型、步骤编号、工具名称/ID、输入输出、错误信息等）
- **`Logger`** (interface) — 日志器接口，`Log(Event)` + `Close() error`
- **`SlogBridge`** — `Logger` 的 log/slog 实现（零值不可用，经 `NewSlogBridge` 构造）

### 函数

- `Noop() Logger` — 返回丢弃所有事件的空日志器
- `NewMemoryLogger() *MemoryLogger` — 创建内存日志器，用于单元测试
- `NewFileLogger(path string) (Logger, error)` — 创建 JSONL 文件日志器，用于 E2E 测试
- `NewSlogBridge(l *slog.Logger) Logger` — 创建写向 l 的桥接器（l 为 nil 回落 `slog.Default()`）；`Close` 恒返回 nil

### 方法

- `(*MemoryLogger) Events() []Event` — 返回已记录的所有事件的副本（线程安全）

### SlogBridge 的事件映射

| `Event.Type` | 发射 | 级别 | 字段 |
|---|---|---|---|
| `tool_call` | ✓ | INFO | step, tool, input（原始 JSON 字符串） |
| `safety_block` | ✓ | WARN | step, tool, input |
| `tool_result` 且 `Error ≠ ""` | ✓ | WARN | step, err（仅分发失败；无输出正文） |
| `tool_result` 其他 | ✗ | — | 命令输出一律不打 |
| `api_error` / `audit_error` | ✓ | ERROR | step, err |
| `run_end` | ✓ | INFO | steps（= `Step`）, stop_reason |
| `user_input` / `step_start` / `response` / `context_compressed` | ✗ | — | 与 webapi 的 `chat input` 重复或仅 UI 关心 |

## 依赖

**标准库：** `bufio`、`context`、`encoding/json`、`log/slog`、`os`、`sync`

**第三方库：** 无

**内部包：** 无

## 设计重点

### 接口驱动，策略分离

通过 `Logger` 接口抽象，三种实现分别服务于不同场景（生产丢弃、单元测试内存缓冲、E2E 文件持久化）。

### JSONL 格式

选择 JSON Lines 格式，便于流式写入和后续逐行解析，无需一次性加载整个日志文件。

### 并发安全保证

MemoryLogger 和 FileLogger 均使用 `sync.Mutex` 保护共享状态，`Events()` 返回深拷贝。

### json.RawMessage 延迟解析

`Event.Input` 使用 `json.RawMessage`，保留原始 JSON 字节，避免不必要的反序列化开销。
