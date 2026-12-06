// InputBar.tsx 输入区：Enter 提交、Shift+Enter 换行；busy 时 Enter 入队（队列条显示在
// 上方，本轮 done 后由 App 自动发队首）、按钮变「停止」；Esc 全局取消任务——window 级
// 监听，不依赖输入框焦点；仅所属 tab 激活的实例注册（终端 tab 激活时 Esc 归 xterm）。
// 任何弹窗打开（modalOpen）或其他处理器已认领（defaultPrevented）时不取消。
// 门禁与队列归约见 ../inputRules。
import { useEffect, useState } from "react";
import type { KeyboardEvent as ReactKeyboardEvent } from "react";
import { shouldCancelOnEscape } from "../inputRules";

interface Props {
  busy: boolean;
  disabled?: boolean; // 未选对话目标时禁发（目标选择器在上方）
  active: boolean; // 所属对话 tab 是否激活：仅激活实例注册全局 Esc
  modalOpen: boolean;
  queue: string[]; // 待发送队列（App 按会话持有）
  onSubmit: (text: string) => void;
  onEnqueue: (text: string) => void;
  onDequeue: (index: number) => void;
  onClearQueue: () => void;
  onCancel: () => void;
}

export default function InputBar({
  busy,
  disabled = false,
  active,
  modalOpen,
  queue,
  onSubmit,
  onEnqueue,
  onDequeue,
  onClearQueue,
  onCancel,
}: Props) {
  const [text, setText] = useState("");

  const send = () => {
    const line = text.trim();
    if (line === "" || disabled) {
      return;
    }
    // busy → 入队等 done 自动发；非 busy 直接提交。即便队列非空也直接提交——
    // 「非 busy ∧ 队列非空」按构造不可达（flush 与乐观置忙同批次），真出现则新消息
    // 插队、旧队列在其 done 后照常 flush，自愈。
    if (busy) {
      onEnqueue(line);
    } else {
      onSubmit(line);
    }
    setText("");
  };

  const onKeyDown = (e: ReactKeyboardEvent<HTMLTextAreaElement>) => {
    if (e.key === "Enter" && !e.shiftKey) {
      e.preventDefault();
      send();
    }
  };

  // 全局 Esc 取消。textarea 上不再单独处理 Esc（否则同一按键双触发）。
  useEffect(() => {
    if (!active) {
      return;
    }
    const onKey = (e: KeyboardEvent) => {
      if (shouldCancelOnEscape({ key: e.key, defaultPrevented: e.defaultPrevented, busy, modalOpen, disabled })) {
        onCancel();
      }
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [active, busy, modalOpen, disabled, onCancel]);

  const placeholder = disabled
    ? "请先选择本次对话的目标主机…"
    : busy
      ? "任务执行中… Enter 排队下一条 · Esc 或「停止」取消当前任务"
      : "输入消息，Enter 发送 · Shift+Enter 换行 · /inspect 巡检 · /install 安装";

  return (
    <div className="inputbar">
      {queue.length > 0 && (
        <div className="queue-strip">
          <div className="queue-head">
            <span>⏳ 排队 {queue.length} 条 · 本轮结束后自动发送</span>
            {queue.length >= 2 && (
              <button className="queue-clear" onClick={onClearQueue}>
                清空
              </button>
            )}
          </div>
          {queue.map((q, i) => (
            <div key={i} className="queue-item">
              <span className="queue-text" title={q}>
                {q}
              </span>
              <button className="queue-x" title="移除" onClick={() => onDequeue(i)}>
                ×
              </button>
            </div>
          ))}
        </div>
      )}
      <div className="inputbar-row">
        <textarea
          value={text}
          rows={3}
          disabled={disabled}
          placeholder={placeholder}
          onChange={(e) => setText(e.target.value)}
          onKeyDown={onKeyDown}
        />
        <button
          className={busy ? "btn danger" : "btn primary"}
          disabled={disabled || (!busy && text.trim() === "")}
          onClick={busy ? onCancel : send}
        >
          {busy ? "停止" : "发送"}
        </button>
      </div>
    </div>
  );
}
