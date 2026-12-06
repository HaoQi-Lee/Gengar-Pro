// inputRules.test.ts 输入区决策纯函数测试：队列归约与全局 Esc 门禁（表驱动）。
import { describe, expect, it } from "vitest";
import { reduceQueue, shouldCancelOnEscape } from "./inputRules";
import type { EscapeCond } from "./inputRules";

describe("reduceQueue", () => {
  it("enqueue 追加到队尾（FIFO）", () => {
    expect(reduceQueue(["a"], { type: "enqueue", text: "b" })).toEqual(["a", "b"]);
    expect(reduceQueue([], { type: "enqueue", text: "x" })).toEqual(["x"]);
  });
  it("dequeue 按下标移除：队首 / 中间 / 队尾", () => {
    const q = ["a", "b", "c"];
    expect(reduceQueue(q, { type: "dequeue", index: 0 })).toEqual(["b", "c"]);
    expect(reduceQueue(q, { type: "dequeue", index: 1 })).toEqual(["a", "c"]);
    expect(reduceQueue(q, { type: "dequeue", index: 2 })).toEqual(["a", "b"]);
  });
  it("dequeue 越界或负数：无操作，返回同一引用（调用方据此跳过 setState）", () => {
    const q = ["a"];
    expect(reduceQueue(q, { type: "dequeue", index: 1 })).toBe(q);
    expect(reduceQueue(q, { type: "dequeue", index: -1 })).toBe(q);
  });
  it("clear 清空为空数组", () => {
    expect(reduceQueue(["a", "b"], { type: "clear" })).toEqual([]);
  });
  it("shift 去队首；空队列返回同一引用", () => {
    expect(reduceQueue(["a", "b"], { type: "shift" })).toEqual(["b"]);
    const empty: string[] = [];
    expect(reduceQueue(empty, { type: "shift" })).toBe(empty);
  });
  it("所有操作不修改原数组", () => {
    const q = ["a", "b"];
    reduceQueue(q, { type: "enqueue", text: "c" });
    reduceQueue(q, { type: "dequeue", index: 0 });
    reduceQueue(q, { type: "shift" });
    reduceQueue(q, { type: "clear" });
    expect(q).toEqual(["a", "b"]);
  });
});

describe("shouldCancelOnEscape", () => {
  const ok: EscapeCond = { key: "Escape", defaultPrevented: false, busy: true, modalOpen: false, disabled: false };
  it("全条件满足 → 取消", () => {
    expect(shouldCancelOnEscape(ok)).toBe(true);
  });
  const blocks: [string, Partial<EscapeCond>][] = [
    ["非 Escape 键", { key: "Enter" }],
    ["已被其他处理器 preventDefault", { defaultPrevented: true }],
    ["非 busy", { busy: false }],
    ["有弹窗打开（Esc 归弹窗）", { modalOpen: true }],
    ["选目标中（输入区禁用）", { disabled: true }],
  ];
  it.each(blocks)("%s → 不取消", (_name, patch) => {
    expect(shouldCancelOnEscape({ ...ok, ...patch })).toBe(false);
  });
});
