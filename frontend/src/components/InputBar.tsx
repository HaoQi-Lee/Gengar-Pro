// InputBar.tsx 输入区：Enter 提交、Shift+Enter 换行；busy 时按钮变「停止」，
// Esc 全局取消任务——window 级监听，不依赖输入框焦点（点聊天区/弹窗刚关焦点在
// body 都能取消）；仅所属 tab 激活的实例注册（终端 tab 激活时 Esc 归 xterm）。
// 任何弹窗打开（modalOpen）或其他处理器已认领（defaultPrevented）时不取消，
// 避免误杀任务。门禁规则见 inputRules.shouldCancelOnEscape。
import { useEffect, useState } from "react";
import type { KeyboardEvent as ReactKeyboardEvent } from "react";
import { shouldCancelOnEscape } from "../inputRules";

interface Props {
  busy: boolean;
  disabled?: boolean; // 未选对话目标时禁发（目标选择器在上方）
  active: boolean; // 所属对话 tab 是否激活：仅激活实例注册全局 Esc
  modalOpen: boolean;
  onSubmit: (text: string) => void;
  onCancel: () => void;
}

export default function InputBar({ busy, disabled = false, active, modalOpen, onSubmit, onCancel }: Props) {
  const [text, setText] = useState("");

  const send = () => {
    const line = text.trim();
    if (line === "" || busy) {
      return;
    }
    onSubmit(line);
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

  return (
    <div className="inputbar">
      <textarea
        value={text}
        rows={3}
        disabled={disabled}
        placeholder={
          disabled
            ? "请先选择本次对话的目标主机…"
            : busy
              ? "任务执行中…（Esc 取消）"
              : "输入消息，Enter 发送 · Shift+Enter 换行 · /inspect 巡检 · /install 安装"
        }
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
  );
}
