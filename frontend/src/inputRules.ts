// inputRules.ts 输入区决策的纯函数层（设计：docs/superpowers/specs/2026-12-06-chat-input-queue-cancel-design.md）：
// 1. reduceQueue——忙时排队队列的归约（App.updateQueue 消费）；
// 2. shouldCancelOnEscape——全局 Esc 取消任务的门禁（InputBar 的 window 监听消费）。
// 两者无副作用；无操作时返回同一引用，调用方据此跳过 setState。
export type QueueAction =
  | { type: "enqueue"; text: string }
  | { type: "dequeue"; index: number }
  | { type: "clear" }
  | { type: "shift" };

/** 队列归约。dequeue 越界/负数、shift 空队列 → 原引用返回。 */
export function reduceQueue(q: string[], action: QueueAction): string[] {
  switch (action.type) {
    case "enqueue":
      return [...q, action.text];
    case "dequeue": {
      if (action.index < 0 || action.index >= q.length) {
        return q;
      }
      return q.filter((_, i) => i !== action.index);
    }
    case "clear":
      return [];
    case "shift":
      return q.length === 0 ? q : q.slice(1);
  }
}

export interface EscapeCond {
  key: string;
  defaultPrevented: boolean; // 其他处理器（弹窗等）已认领
  busy: boolean;
  modalOpen: boolean; // 任一 overlay 打开：Esc 归弹窗
  disabled: boolean; // 选目标中：输入区禁用
}

/** 全局 Esc 是否取消当前任务。「所属 tab 是否激活」不在此判断——
 *  由仅激活实例注册监听来保证（终端 tab 激活时无实例监听，Esc 归 xterm）。 */
export function shouldCancelOnEscape(c: EscapeCond): boolean {
  return c.key === "Escape" && !c.defaultPrevented && c.busy && !c.modalOpen && !c.disabled;
}
