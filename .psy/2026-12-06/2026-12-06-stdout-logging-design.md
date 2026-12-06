# 服务端 stdout 运行日志设计

日期：2026-12-06 · 状态：已批准（方案 A：slog 统一日志 + Agent 事件桥接；默认文本行；终端只记开关；只记命令不记结果）

## 背景与目标

用户反馈：程序本身的日志太少——所有用户输入、以及经 AI 分析形成的命令，都要输出到标准输出。

### 现状事实

- `main.go` 只有启动/关停几行 `log.Printf`，且走 **stderr**（Go `log` 包默认）；运行期（HTTP 请求、对话、工具调用）零输出。
- Agent 内部已有结构化事件 `observability.Event`（`internal/observability/e2elog.go`）：`user_input` / `tool_call`（含 `ToolName` + 完整 `Input` JSON）/ `tool_result` / `safety_block` / `api_error` / `run_end` / `step_start` / `response` / `context_compressed` / `audit_error`。web 服务组装 Agent 时未挂 logger，`agent.New` 默认 `observability.Noop()`——**AI 形成的命令已经在这层截到，只是没有出口**。
- 用户输入的完整截点在 webapi：`handleSubmitChat`（含斜杠命令，带用户名 + 会话 id，紧邻审计 `chat_input`）、`handleResolveConfirm` / `handleResolveAsk`、`handleCancelChat`、`handleSetScope`、`handleLogin` / `handleLogout`、`handleTermOpen` / `handleTermClose`。审计文件已记这些，stdout 没有。
- Go 1.26（`log/slog` 可用）。e2e（`internal/e2e/webapi/serverproc.go`）按 `/api/health` 判活、仅在失败时打印进程输出——加 stdout 日志不影响测试。README 的 systemd 单元未设 `StandardOutput`，stdout 进 journal。
- `webapi.New` 仅 `main.go` 与测试 helper `newTestServer` / `newTestServerAt` 调用——logger 作参数注入代价极小。
- 对话/终端 WS 升级依赖 `http.Hijacker`：访问日志若包装 `ResponseWriter` 取状态码，必须透传 `Hijacker`/`Flusher`。

### 已确认约束（用户决定）

- 默认**人读文本行**；`-log-format json` 可切 JSON 行（两者都实现，只选默认）。
- **不记终端按键**（终端里可能输密码），只记终端开/关。
- **只记命令，不记结果**：stdout 不出现任何命令输出。

## 方案对比

| | A. `log/slog` 统一日志 + Agent 事件桥接 | B. `ui.Sink` 加 stdout 分身 | C. 审计流镜像到 stdout |
|---|---|---|---|
| 命令出现时机 | LLM 刚形成、确认之前即有 `tool call` | 同左（`ToolCallStart`） | 执行完才落（审计是事后合规语义） |
| 用户/会话上下文 | `logger.With(user, session)` 自动带 | sink 无，需另包 | 有 |
| 代价 | ~10 处打点 + 一个 ~50 行桥接器；agent.go/appcore 零改动 | 须跳过逐 token 的 delta；`ConfirmBatch`/`AskUser` 阻塞方法透传；`display` 是格式化摘要非原始 input | 审计可被禁用→stdout 日志随之消失；输出体量需截断；无访问/生命周期日志 |

选 **A**。`slog.SetDefault` 还会把现有 `log.Printf` / `log.Fatalf` 桥接到同一 handler（stdlib 文档化行为）——main.go 的生命周期日志不改一行即从 stderr 迁到 stdout、格式统一。

## 架构

```
main.go ──newLogger(-log-format)──► slog.SetDefault ──► stdout
                 │
                 └─ webapi.New(core, audit, static, log)
                        ├─ Server.log（nil → slog.Default()）
                        ├─ 访问日志中间件（mux 级，/api/*，跳过 /api/health）
                        ├─ 用户输入打点：chat/confirm/ask/cancel/scope/login/logout/term
                        └─ rebuildAgent ──► agent.WithLogger(NewSlogBridge(log.With(user, session)))
                                                  └─ internal/observability/slog.go：
                                                     Event → slog 记录（按类型映射 发射/级别/字段）
```

### 日志器（`main.go`）

- 新增 flag `-log-format text|json`，默认 `text`（与 `-data`/`-listen`/`-master-key-file` 同风格）。
- `newLogger(w io.Writer, format string) (*slog.Logger, error)`（main 传 `os.Stdout`；单测传 `bytes.Buffer`）：`text` → `slog.NewTextHandler(w, nil)`；`json` → `slog.NewJSONHandler(w, nil)`；其他值 → 返回 error，main 以 `log.Fatalf("-log-format 需为 text 或 json")` 退出。helper 不直接 Fatal，便于单测。
- `slog.SetDefault(l)`。此后 `log.Printf`/`log.Fatalf`（main.go 既有调用）经同一 handler 输出。
- 文本行由 `strconv.Quote` 转义：多行输入压成一行，无日志注入。

示例：

```
time=… level=INFO msg="http request" method=POST path=/api/chat user=alice remote=10.0.0.8 status=200 dur=1ms
time=… level=INFO msg="chat input" user=alice session=3f9a1c2b scope=web-01、web-02 text="看看磁盘使用情况"
time=… level=INFO msg="tool call" user=alice session=3f9a1c2b step=1 tool=execute_command input={"command":"df -h","hosts":["web-01","web-02"]}
time=… level=INFO msg="confirm" user=alice session=3f9a1c2b id=p3 approved=true
time=… level=INFO msg="run end" user=alice session=3f9a1c2b steps=1 stop_reason=end_turn
time=… level=WARN msg="safety block" user=bob session=77de01aa step=2 tool=execute_command input={"command":"rm -rf /tmp/x","hosts":["db-01"]}
time=… level=INFO msg="ask answer" user=bob session=77de01aa id=p4 answer="删除"
time=… level=INFO msg="terminal open" user=alice host=web-01 session=9c1d…
time=… level=INFO msg="task cancel" user=alice session=3f9a1c2b
time=… level=ERROR msg="api_error" user=alice session=3f9a1c2b step=3 err="context deadline exceeded"
```

### 打点清单

**用户输入——webapi 显式打点，紧邻现有审计调用**

| msg | 位置 | 字段 |
|---|---|---|
| `http request` | mux 级中间件，handler 返回后 | method, path, user（未登录 `-`）, remote（`clientIP(r)`）, status, dur |
| `login` | `handleLogin` 的 `login_fail` / `login_ok` 审计旁 | user, ok, remote（**绝不记密码**） |
| `logout` | `handleLogout` 的 `logout` 审计旁 | user |
| `chat input` | `handleSubmitChat` 的 `chat_input` 审计旁 | user, session, scope, text（`strings.TrimSpace(req.Text)` 原始输入，含斜杠命令；不含服务端加的目标前缀） |
| `scope set` | `handleSetScope` 的 `SetPinned` 之后 | user, session, hosts（`scopeNames(cs)`，空 = 清空） |
| `confirm` | `handleResolveConfirm` 认领成功分支 | user, session, id, approved（reqs 不在决议请求里，不记条数——前面逐条 `tool call` 已列） |
| `ask answer` | `handleResolveAsk` 认领成功分支 | user, session, id, answer |
| `task cancel` | `handleCancelChat` 的 `cancel != nil` 分支 | user, session |
| `terminal open` / `terminal close` | `handleTermOpen` / `handleTermClose` 的 `logTerm` 审计旁 | user, host（close 时 `-`）, session |

**AI 形成的命令——Agent 事件桥接**（`internal/observability/slog.go`，`NewSlogBridge(l *slog.Logger) Logger`）

| `Event.Type` | 发射 | 级别 | 字段 |
|---|---|---|---|
| `tool_call` | ✓ | INFO | step, tool, input（`string(ev.Input)` 原始 JSON，完整无损） |
| `safety_block` | ✓ | WARN | step, tool, input |
| `tool_result` 且 `Error ≠ ""` | ✓ | WARN | step, tool, err（仅分发失败：未知工具/resolver 失败等；**无输出正文**） |
| `tool_result` 其他（成功或命令非零退出） | ✗ | — | 命令输出一律不打 |
| `api_error` / `audit_error` | ✓ | ERROR | step, err |
| `run_end` | ✓ | INFO | steps（= `ev.Step`）, stop_reason |
| `user_input` / `step_start` / `response` / `context_compressed` | ✗ | — | `user_input` 已由 `chat input` 覆盖（且带目标前缀）；其余为噪音或仅 UI 关心 |

`rebuildAgent`：`cs.sess.BuildAgent(&cfgSnap, cs.sink, s.csns, al, cs.agentSID, agent.WithLogger(observability.NewSlogBridge(s.log.With("user", cs.owner, "session", cs.id))))`——`BuildAgent` 的 `extra ...agent.Option` 已存在，appcore/agent 不改。

### 访问日志中间件

- `New` 里 `s.mux` 组装完后外包一层 `s.accessLog(http.Handler)`；只记 `r.URL.Path` 以 `/api/` 开头的请求，跳过 `/api/health`。
- 状态码经 `statusWriter` 包装（`WriteHeader` 记录首次状态码；未显式写则 200）；**实现 `http.Hijacker` 与 `http.Flusher` 透传**，否则 gorilla/websocket 的 `Upgrade` 对 `/api/ws/*` 失败。gorilla 经 Hijack 直写 101 响应、不经 `WriteHeader`，故 `Hijack()` 被调用时包装器置 `status=101`。
- user：handler 返回后调 `s.currentUser(r)`（cookie 仍在 `r` 上；未登录 → `-`）。多一次会话查找，内网低频请求可接受。
- WS 连接在 handler 返回（即断开）时落一行，`status=101`、`dur` = 连接时长。
- 主机增删改/设置/用户管理等不另打点，靠此行覆盖；**请求体不记**（主机表单、设置含 API Key/私钥/密码）。

## 代码落点

| 文件 | 改动 |
|---|---|
| `main.go` | `-log-format` flag；`newLogger(w io.Writer, format string) (*slog.Logger, error)`；`slog.SetDefault`；`webapi.New(..., log)` |
| `main_test.go` | `TestNewLogger`：`json` 产出可 `json.Unmarshal`；`text` 含 `level=INFO`；非法值返回 error |
| `internal/observability/slog.go`（新） | `NewSlogBridge(l *slog.Logger) Logger`，`Close()` no-op；按上表映射 |
| `internal/observability/slog_test.go`（新） | 表驱动：各事件类型 是否发射/级别/字段；成功 `tool_result` 与 `user_input` 不发射；`user`/`session` 上下文属性随 `With` 带出 |
| `internal/webapi/server.go` | `Server.log *slog.Logger`；`New(core, auditLog, static, log)`（nil → `slog.Default()`）；`rebuildAgent` 传 `agent.WithLogger`；`accessLog` 中间件 + `statusWriter` |
| `internal/webapi/chat.go` | `chat input` / `scope set`（scope 在 hosts.go）/ `confirm` / `ask answer` / `task cancel` 打点 |
| `internal/webapi/hosts.go` | `scope set` 打点 |
| `internal/webapi/auth.go` | `login` / `logout` 打点 |
| `internal/webapi/termws.go` | `terminal open` / `terminal close` 打点 |
| `internal/webapi/*_test.go` helper | `newTestServer` / `newTestServerAt` 传 `slog.New(slog.NewTextHandler(&buf, nil))`；新增用例断言缓冲 |
| `README.md` / SPEC | psy-sync：`-log-format` flag、systemd/journal 说明、打点清单 |

## 明确不记

- 命令输出与 AI 回复文本（用户选择）；由此 stdout 看不出命令成败，仅分发失败有 `tool error`。若日后需要，桥接器加一个不带正文的 `tool done ok=… bytes=…` case 即可。
- 终端按键。
- 任何请求体，除聊天文本与 ask 回答外。
- 健康探测、静态资源请求。
- 远端 shell 退出（前端随后走 close，已有 `terminal close`）。

## 测试

- `main_test.go`：`newLogger("json")` 无错且输出可 `json.Unmarshal`；`newLogger("text")` 无错且输出含 `level=INFO`；`newLogger("yaml")` 返回 error。
- `observability/slog_test.go`：`Event` → `bytes.Buffer`（TextHandler），逐类型断言：发射/不发射、级别、`tool=`/`input=`/`err=`/`step=`/`stop_reason=` 字段；`slog.Logger.With("user","alice","session","s1")` 后输出含这两个属性。
- webapi（复用现有 `doJSON` 等工具）：提交消息 → 缓冲含 `msg="chat input"` 且 `user=` `session=` `text=` 正确；确认/提问/取消/目标设定/登录成功与失败/登出各一行；`terminal open/close` 一行；访问日志含 `status=200` 与 `status=401`；**现有 WS 升级类用例（对话流、终端流）全部照常通过**——这是 Hijacker 透传的证据。
- e2e 不受影响（health 判活）。
- 手动：`go run . --listen 127.0.0.1:8080` 跑一轮含确认的对话，逐行对照示例；`-log-format json` 下 `| jq .` 可解析；`/api/health` 不产生访问日志。
