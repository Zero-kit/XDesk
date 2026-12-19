import { useEffect, useRef, useState } from "react";
import { ArrowDown, ArrowLeft, ArrowRight, ArrowUp, Keyboard, Send, X } from "lucide-react";
import { Button, Input } from "../ui";

interface TouchControlBarProps {
  visible: boolean;
  deviceOs?: string;
  sendCtrl: (jsonText: string) => boolean;
  onClose: () => void;
}

const MODIFIERS = [
  { label: "Ctrl", vk: 0x11 },
  { label: "Alt", vk: 0x12 },
  { label: "Shift", vk: 0x10 },
  { label: "Win", vk: 0x5b },
] as const;

const QUICK_KEYS = [
  { label: "Esc", vk: 0x1b },
  { label: "Tab", vk: 0x09 },
  { label: "Del", vk: 0x2e },
  { label: "Enter", vk: 0x0d },
] as const;

export function TouchControlBar({ visible, deviceOs, sendCtrl, onClose }: TouchControlBarProps) {
  const [latched, setLatched] = useState<number[]>([]);
  const [textOpen, setTextOpen] = useState(false);
  const [textValue, setTextValue] = useState("");
  const inputRef = useRef<HTMLInputElement | null>(null);
  const latchedRef = useRef<number[]>([]);
  latchedRef.current = latched;

  useEffect(() => {
    return () => {
      for (const vk of latchedRef.current) {
        sendCtrl(JSON.stringify({ type: "key", vk, down: false }));
      }
    };
  }, []);

  if (!visible) return null;

  const toggleModifier = (vk: number) => {
    const active = latched.includes(vk);
    if (active) {
      sendCtrl(JSON.stringify({ type: "key", vk, down: false }));
      setLatched((prev) => prev.filter((k) => k !== vk));
    } else {
      sendCtrl(JSON.stringify({ type: "key", vk, down: true }));
      setLatched((prev) => [...prev, vk]);
    }
  };

  const tapKey = (vk: number) => {
    sendCtrl(JSON.stringify({ type: "key", vk, down: true }));
    sendCtrl(JSON.stringify({ type: "key", vk, down: false }));
    if (latched.length > 0) {
      for (const modVk of latched) {
        sendCtrl(JSON.stringify({ type: "key", vk: modVk, down: false }));
      }
      setLatched([]);
    }
  };

  const sendSoftKeyboardText = () => {
    const text = textValue;
    if (!text) return;
    const remoteIsMac = /mac|darwin/i.test(deviceOs || "");
    const modVk = remoteIsMac ? 0x5b : 0x11; // MetaLeft on macOS, Control on Windows/Linux
    sendCtrl(JSON.stringify({ type: "clipboard.text", text }));
    window.setTimeout(() => {
      sendCtrl(JSON.stringify({ type: "key", vk: modVk, down: true }));
      sendCtrl(JSON.stringify({ type: "key", vk: 0x56, down: true }));
      sendCtrl(JSON.stringify({ type: "key", vk: 0x56, down: false }));
      sendCtrl(JSON.stringify({ type: "key", vk: modVk, down: false }));
    }, 45);
    setTextValue("");
  };

  const stopEvents = {
    onClick: (e: React.MouseEvent) => e.stopPropagation(),
    onMouseDown: (e: React.MouseEvent) => e.stopPropagation(),
    onMouseUp: (e: React.MouseEvent) => e.stopPropagation(),
    onTouchStart: (e: React.TouchEvent) => e.stopPropagation(),
    onTouchMove: (e: React.TouchEvent) => e.stopPropagation(),
    onTouchEnd: (e: React.TouchEvent) => e.stopPropagation(),
  };

  return (
    <div
      {...stopEvents}
      className="fixed bottom-3 left-1/2 -translate-x-1/2 z-30 max-w-[96vw] flex flex-col items-center gap-1.5 pointer-events-auto cursor-default"
    >
      {textOpen && (
        <div className="w-[min(420px,92vw)] px-2.5 py-1.5 rounded-lg bg-light-surface/95 dark:bg-dark-surface/95 backdrop-blur-md border border-light-border dark:border-dark-border shadow-lg flex items-center gap-1.5 animate-panel-enter">
          <Input
            ref={inputRef}
            type="text"
            value={textValue}
            onChange={(e) => setTextValue(e.target.value)}
            onKeyDown={(e) => {
              e.stopPropagation();
              if (e.key === "Enter") {
                e.preventDefault();
                if (textValue) {
                  sendSoftKeyboardText();
                } else {
                  tapKey(0x0d);
                }
              } else if (e.key === "Backspace" && !textValue) {
                e.preventDefault();
                tapKey(0x08);
              }
            }}
            placeholder="输入文字发送至远端（支持中英文）…"
            className="h-8 flex-1 min-w-0 text-[13px]"
          />
          <Button variant="primary" size="xs" onClick={sendSoftKeyboardText} disabled={!textValue} className="h-8 px-2.5">
            <Send className="w-3.5 h-3.5" />
            <span>发送</span>
          </Button>
          <Button variant="secondary" size="xs" title="退格 (Backspace)" onClick={() => tapKey(0x08)} className="h-8 px-2">
            ⌫
          </Button>
        </div>
      )}

      <div className="px-2.5 py-1.5 rounded-xl bg-light-surface/90 dark:bg-dark-surface/90 backdrop-blur-md border border-light-border dark:border-dark-border shadow-lg flex items-center gap-1 overflow-x-auto max-w-full">
        {MODIFIERS.map((m) => {
          const active = latched.includes(m.vk);
          return (
            <button
              key={m.label}
              type="button"
              onClick={() => toggleModifier(m.vk)}
              className={`px-2 py-1 rounded text-[12px] font-medium border shrink-0 transition-colors ${
                active
                  ? "bg-emerald-surface border-emerald-border text-emerald-text dark:bg-online/20 dark:border-online/40 dark:text-online"
                  : "bg-light-surface-subtle/80 dark:bg-dark-surface-subtle/80 border-light-border dark:border-dark-border text-light-on-surface dark:text-dark-on-surface"
              }`}
            >
              {m.label}
            </button>
          );
        })}

        <div className="w-px h-4 bg-light-border dark:bg-dark-border mx-0.5 shrink-0" />

        {QUICK_KEYS.map((k) => (
          <button
            key={k.label}
            type="button"
            onClick={() => tapKey(k.vk)}
            className="px-2 py-1 rounded text-[12px] font-medium bg-light-surface-subtle/80 dark:bg-dark-surface-subtle/80 border border-light-border dark:border-dark-border text-light-on-surface dark:text-dark-on-surface active:opacity-70 shrink-0"
          >
            {k.label}
          </button>
        ))}

        <div className="w-px h-4 bg-light-border dark:bg-dark-border mx-0.5 shrink-0" />

        <button
          type="button"
          aria-label="左方向键"
          onClick={() => tapKey(0x25)}
          className="p-1.5 rounded bg-light-surface-subtle/80 dark:bg-dark-surface-subtle/80 border border-light-border dark:border-dark-border text-light-on-surface dark:text-dark-on-surface shrink-0"
        >
          <ArrowLeft className="w-3.5 h-3.5" />
        </button>
        <button
          type="button"
          aria-label="上方向键"
          onClick={() => tapKey(0x26)}
          className="p-1.5 rounded bg-light-surface-subtle/80 dark:bg-dark-surface-subtle/80 border border-light-border dark:border-dark-border text-light-on-surface dark:text-dark-on-surface shrink-0"
        >
          <ArrowUp className="w-3.5 h-3.5" />
        </button>
        <button
          type="button"
          aria-label="下方向键"
          onClick={() => tapKey(0x28)}
          className="p-1.5 rounded bg-light-surface-subtle/80 dark:bg-dark-surface-subtle/80 border border-light-border dark:border-dark-border text-light-on-surface dark:text-dark-on-surface shrink-0"
        >
          <ArrowDown className="w-3.5 h-3.5" />
        </button>
        <button
          type="button"
          aria-label="右方向键"
          onClick={() => tapKey(0x27)}
          className="p-1.5 rounded bg-light-surface-subtle/80 dark:bg-dark-surface-subtle/80 border border-light-border dark:border-dark-border text-light-on-surface dark:text-dark-on-surface shrink-0"
        >
          <ArrowRight className="w-3.5 h-3.5" />
        </button>

        <div className="w-px h-4 bg-light-border dark:bg-dark-border mx-0.5 shrink-0" />

        <button
          type="button"
          title="呼出软键盘输入文字"
          onClick={() => {
            setTextOpen((v) => {
              const next = !v;
              if (next) window.setTimeout(() => inputRef.current?.focus(), 40);
              return next;
            });
          }}
          className={`inline-flex items-center gap-1 px-2 py-1 rounded text-[12px] font-medium border shrink-0 ${
            textOpen
              ? "bg-emerald-surface border-emerald-border text-emerald-text dark:bg-online/20 dark:border-online/40 dark:text-online"
              : "bg-light-surface-subtle/80 dark:bg-dark-surface-subtle/80 border-light-border dark:border-dark-border text-light-on-surface dark:text-dark-on-surface"
          }`}
        >
          <Keyboard className="w-3.5 h-3.5" />
          <span>键盘</span>
        </button>

        <button
          type="button"
          title="隐藏触控虚拟按键栏"
          onClick={onClose}
          className="p-1.5 rounded text-light-muted-text dark:text-dark-muted-text hover:text-light-on-surface dark:hover:text-dark-on-surface shrink-0"
        >
          <X className="w-3.5 h-3.5" />
        </button>
      </div>
    </div>
  );
}
