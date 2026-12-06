# 对话忙时排队 + 可见取消入口设计

日期：2026-12-06 · 状态：已批准（排队 + 停止按钮 + 全局 Esc；停止后队列自动发下一条）

## 背景与目标

用户反馈：Agent 思考/操作期间「没法输入新的命令，也没法终止当前的交互」。

根因排查结论：**后端取消链路完整，缺口全在前端可发现性。**

- 「没法输入」= 单任务锁（设计既定，`.psy/2026-10-21/…desktop-design.md` §单任务锁）+ 前端静默拒绝：`InputBar.send()` 在 busy 时直接 `return`，按 Enter 零反馈；后端 `handleSubmitChat` 同样拒绝。
- 「没法终止」= 唯一取消入口是 textarea 上的 Esc（`InputBar.tsx:30`），没有可见按钮。以下情况静默失效：
  - 输入框失焦（点聊天区/工具行/标签页，或确认弹窗关闭后焦点掉到 `<body>`）——没有全局监听；
  - 用户已在输入框打了字 → placeholder「任务执行中…（Esc 取消）」被遮住，唯一提示消失；
  - `cancel()` 无 toast、错误被 `.catch(() => {})` 吞掉。
- 已验证后端：`handleCancelChat` → ctx cancel + `CancelPendings()`；ctx 一路传到 `http.NewRequestWithContext`（LLM 流）、SSH executor 的 `ctx.Err()`、agent 流循环 `case <-ctx.Done()`。请求发出即可掐断任务。

目标：

1. busy 期间 Enter 不再丢弃——进入队列，本轮 `done` 后自动发送。
2. 取消入口可见、不依赖输入框焦点：「停止」按钮 + 全局 Esc；取消有反馈。

## 已确认约束

- 不解除单任务锁（并发 SSH + 多确认弹窗归属语义复杂，设计文档已否决）。
- 前端无 jsdom/RTL：测试只覆盖纯函数层（`vitest run`，node 环境），组件不测——沿用 `timing.ts` 的「纯逻辑层可测、组件薄」模式。
- 停止/取消后，队列里的下一条**自动发出**（用户确认）。「停掉这个，跑下一个」是自然流；想全停先点队列的 ×/清空。

## 行为规格

### 排队

- busy 时 Enter（或点按钮）→ `onEnqueue(line)`：消息进入该对话 tab 的 FIFO 队列，输入框清空。
- 不 busy 时 Enter → 直接 `onSubmit(line)`（现有路径）。即便队列非空也直接提交——`!busy ∧ queue≠∅` 按构造不可达（见不变量），若出现则新消息插队、旧队列在其 done 后照常 flush，自愈。
- 队列 FIFO、无上限、不可编辑（删了重打）、不跨刷新持久化（与现在丢输入框草稿一致）、随 tab 关闭/登出丢弃。
- **不变量**：`queue≠∅ ⇒ busy`。由「flush 与乐观置忙同一批次」保证——见数据流。

### 自动发送

- 收到该会话的 `done` 事件 → 若队列非空：shift 队首，走 `submitTo(sid, line)`（与手动发送完全相同的路径：乐观置忙、追加用户气泡、`turnStartRef`）。
- 无论本轮是正常完成还是被用户取消，`done` 都触发 flush。
- flush 的网络失败（`SubmitMessage` reject）不自动回队：走现有 catch（复位 busy + toast），用户气泡已在消息流中可见。

### 取消入口

1. 「停止」按钮：busy 时替换「发送」（`btn danger`），点击 → `onCancel()`。
2. 全局 Esc：`window` 级 keydown，不要求输入框聚焦。
3. textarea 自身的 Esc 分支**删除**，并入全局，避免双触发。

**全局 Esc 门禁**（全部满足才取消）：`key === "Escape"` ∧ `!defaultPrevented` ∧ busy ∧ 无任何 overlay（`modalOpen`，含确认/提问/设置/表单）∧ 不在选目标（`disabled`）∧ 所属对话 tab 激活（仅激活实例注册监听）。

- 终端 tab 激活时不注册 → Esc 仍归 xterm（发 ESC 字节）。
- Sidebar 右键菜单打开时 Esc 只关菜单：Sidebar 的 Esc 处理（`document` 级）补 `stopPropagation()`，阻止冒泡到 `window`。否则「关个菜单把任务取消了」。
- 确认/提问弹窗打开时 Esc 归弹窗（= 拒绝 / 取消回答），语义不变。弹窗关闭后焦点在 `<body>`，全局 Esc 仍可取消——修掉「弹窗关了 Esc 失效」。

取消时 toast「正在取消当前任务…」（仅在实际发出 `CancelTask` 时）。

### 队列条 UI

输入框上方：

```
⏳ 排队 2 条 · 本轮结束后自动发送                    清空
⏳ /inspect                                            ×
⏳ 查看 nginx 日志                                     ×
[ textarea ]                                     [停止]
```

- 每项单行截断（`title` 悬停全文），× 移除该项；N≥2 显示「清空」。
- placeholder：busy → 「任务执行中… Enter 排队下一条 · Esc 或「停止」取消当前任务」；idle / disabled 不变。

## 数据流

```
Enter(busy) ─→ InputBar.send ─→ onEnqueue ─→ App.updateQueue(sid, enqueue) ─→ queueRef + queueMap
                                                                                            │
server done ─→ onChat ─→ setBusyMap(false)                                                 │
                       → setChats(applyChatEvent done)   ← 必须先于 flush（见下）        │
                       → flush: q = queueRef[sid]; 非空 → updateQueue(shift); submitTo(sid, q[0])
                                                                            │
                       submitTo → setChats(追加 user) + setBusyMap(true) ─┘ 同一批次 ⇒ 不变量成立
```

**顺序约束**：`done` 的归约（`settleHangingTools` + `appendTurnFooter`，从尾部回扫到最近一条 user 消息）必须先于 flush 的用户气泡入队，否则轮尾统计会落在下一轮用户消息之后、且扫到空轮。两者都是函数式 setState，按调用顺序应用——代码上 flush 必须写在 `setChats(applyChatEvent)` 之后。

**为什么队列状态在 App 且带 ref 镜像**：`onChat` 回调随 `subscribeChat` 每个 tab uid 只注册一次（`subsRef` 守卫），是首帧闭包——handler 侧读不到当前 state，只能读 ref。与现有 `sidByUid` / `turnStartRef` 同一套路。`updateQueue(sid, fn)` 统一入口：从 ref 读当前值 → `fn` → 新值写 ref + state（同引用则跳过）。

**为什么 `onReset` 要清队列**：gap 全量重放路径（`events.ts` 客户端断档检测 → `onReset` → `since=0` 重连）会把历史每轮的 `done` 重放一遍，`onChat` 逐个触发。不清队列会按历史轮数误 flush、被服务端单任务锁逐条拒绝。reset 意味着事件流已严重异常，丢弃队列可接受。

## 代码落点

### `frontend/src/App.tsx`

- 新增 `queueMap: Record<string, string[]>` state + `queueRef` 镜像 + `updateQueue(sid, fn)`（`useCallback([])`）。
- `submit(text)` 重构为 `submitTo(sid, text)`（`useCallback([showToast])`，去掉对 `activeChat` 的依赖，`sid === ""` 守卫保留）；`submit` 成为一行包装。
- `onChat`：`done` 分支在现有 `setChats(applyChatEvent)` 之后 flush。
- `clearSid`（`onReset`）：加 `updateQueue(sid, () => [])`。
- rebind（`onHello rebound`）与 `closeChat`：删旧 sid 的 `queueMap` 键与 ref 键（ref 删除在 updater 外）。
- 登出清理（`username === ""` 分支）：`setQueueMap({})`、`queueRef.current = {}`。
- `cancel` → `useCallback([activeSid, showToast])`，发请求时 toast。
- `<InputBar>` 新增 `active={activeTab === t.uid}`、`queue`、`onEnqueue`、`onDequeue`、`onClearQueue`。
- 订阅 effect deps 补 `submitTo`、`updateQueue`（均稳定，不触发重订阅）。

### `frontend/src/components/InputBar.tsx`

- 新 props：`active`、`queue`、`onEnqueue`、`onDequeue`、`onClearQueue`。
- `send()`：`disabled ∨ line===""` → return；`busy` → `onEnqueue`；否则 `onSubmit`；清空输入。
- 按钮：`busy ? 停止(btn danger, onClick=onCancel) : 发送(btn primary)`；`disabled={disabled || (!busy && text.trim()==="")}`。
- 全局 Esc：`useEffect` 注册 `window` keydown，deps `[active, busy, modalOpen, disabled, onCancel]`，内部调 `shouldCancelOnEscape`。textarea `onKeyDown` 只保留 Enter 分支。
- 队列条渲染（结构见上）。

### `frontend/src/inputRules.ts`（新）+ `inputRules.test.ts`

```ts
export type QueueAction =
  | { type: "enqueue"; text: string }
  | { type: "dequeue"; index: number }
  | { type: "clear" }
  | { type: "shift" };

/** 纯归约；无操作时返回同一引用（调用方据此跳过 setState）。 */
export function reduceQueue(q: string[], action: QueueAction): string[];

export interface EscapeCond {
  key: string;
  defaultPrevented: boolean;
  busy: boolean;
  modalOpen: boolean;
  disabled: boolean;
}
export function shouldCancelOnEscape(c: EscapeCond): boolean;
```

### `frontend/src/components/Sidebar.tsx`

Esc 关菜单分支补 `e.stopPropagation()`。

### `frontend/src/styles.css`

- `.inputbar` 改纵向容器；新增 `.inputbar-row`（原 textarea+button 横向行）。
- 新增 `.queue-strip` / `.queue-head` / `.queue-item` / `.queue-text` / `.queue-x`；复用既有 `--border`/`--muted` 等变量与 `.btn.danger`。

### `frontend/SPEC.md`

psy-sync 时同步 InputBar / App / inputRules 条目。

## 测试

`inputRules.test.ts`（vitest，表驱动）：

- `reduceQueue`：enqueue 追加；dequeue 首/中/尾；dequeue 越界 → 同引用；clear → `[]`；shift 去头；shift 空队列 → 同引用。
- `shouldCancelOnEscape`：全条件满足 → true；`key≠Escape` / `defaultPrevented` / `!busy` / `modalOpen` / `disabled` 各自单独 → false。

组件与 App 不测（无 jsdom），靠 build + 手动验证：

- `npm test`、`npm run build`（tsc + vite）通过。
- 手动：① busy 时 Enter → 队列条出现、输入框清空 → done 后队首自动成为用户气泡并开跑；② 队列 ×/清空可用；③ 点聊天区（输入框失焦）后 Esc → toast + 任务停止；④ Sidebar 右键菜单开时 Esc 只关菜单；⑤ 终端 tab 内 Esc 不取消；⑥ 确认弹窗开时 Esc 仍=拒绝，弹窗关闭后再按 Esc 能取消；⑦ 刷新页面队列消失（预期）。

## 非目标

- 解除单任务锁 / 并行任务。
- 队列持久化、上限、编辑。
- 确认弹窗内「取消整个任务」按钮（弹窗开着时按钮在遮罩下不可点；先拒绝再停止）。
- flush 失败自动回队。
- 修复既有「`SubmitMessage` 失败后用户气泡仍留在流里」的行为（与本设计无关，flush 失败同样沿用）。
