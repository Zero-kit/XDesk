import { useEffect, useRef, useState } from "react";
import {
  ArrowDown,
  ArrowLeft,
  ArrowRight,
  ArrowUp,
  ClipboardType,
  Hand,
  Keyboard,
  MousePointer2,
  Send,
  X,
} from "lucide-react";
import { TouchControlMode } from "../../lib/touchMath";
import { Button, Input } from "../ui";

interface TouchControlBarProps {
  visible: boolean;
  deviceOs?: string;
  touchMode: TouchControlMode;
  onTouchModeChange: (next: TouchControlMode) => void;
  zoomScale: number;
  onResetZoom: () => void;
  onTypeClipboard: () => void;
  sendCtrl: (jsonText: string) => boolean;
  onClose: () => void;
}

const QUICK_KEYS = [
  { label: "Esc", vk: 0x1b },
  { label: "Tab", vk: 0x09 },
  { label: "Del", vk: 0x2e },
  { label: "Enter", vk: 0x0d },
] as const;

export function TouchControlBar({
  visible,
  deviceOs,
  touchMode,
  onTouchModeChange,
  zoomScale,
  onResetZoom,
  onTypeClipboard,
  sendCtrl,
  onClose,
}: TouchControlBarProps) {
  const [latched, setLatched] = useState<number[]>([]);
  const [textOpen, setTextOpen] = useState(false);
  const [textValue, setTextValue] = useState("");
  const [typeDirect, setTypeDirect] = useState(false);
  const inputRef = useRef<HTMLInputElement | null>(null);
  const latchedRef = useRef<number[]>([]);
  latchedRef.current = latched;

  const remoteIsMac = /mac|darwin/i.test(deviceOs || "");
  const modifiers = [
    { label: "Ctrl", vk: 0x11 },
    { label: remoteIsMac ? "Opt" : "Alt", vk: 0x12 },
    { label: "Shift", vk: 0x10 },
    { label: remoteIsMac ? "⌘" : "Win", vk: 0x5b },
  ] as const;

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
    if (typeDirect) {
      sendCtrl(JSON.stringify({ type: "input.type", text }));
    } else {
      const modVk = remoteIsMac ? 0x5b : 0x11;
      sendCtrl(JSON.stringify({ type: "clipboard.text", text }));
      window.setTimeout(() => {
        sendCtrl(JSON.stringify({ type: "key", vk: modVk, down: true }));
        sendCtrl(JSON.stringify({ type: "key", vk: 0x56, down: true }));
        sendCtrl(JSON.stringify({ type: "key", vk: 0x56, down: false }));
        sendCtrl(JSON.stringify({ type: "key", vk: modVk, down: false }));
      }, 45);
    }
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
        <div className="w-[min(460px,94vw)] px-2.5 py-1.5 rounded-lg bg-light-surface/95 dark:bg-dark-surface/95 backdrop-blur-md border border-light-border dark:border-dark-border shadow-lg flex items-center gap-1.5 animate-panel-enter">
          <button
            type="button"
            title={
              typeDirect
                ? "模拟键入：逐字键入，兼容锁屏框与密码框"
                : "粘贴发送：写入剪贴板并粘贴，适合长文本"
            }
            onClick={() => setTypeDirect((v) => !v)}
            className={`h-8 px-2 rounded text-[11px] font-medium border shrink-0 transition-colors ${
              typeDirect
                ? "bg-emerald-surface border-emerald-border text-emerald-text dark:bg-online/20 dark:border-online/40 dark:text-online"
                : "bg-light-surface-subtle/80 dark:bg-dark-surface-subtle/80 border-light-border dark:border-dark-border text-light-muted-text dark:text-dark-muted-text"
            }`}
          >
            {typeDirect ? "键入" : "粘贴"}
          </button>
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
            placeholder={
              typeDirect ? "逐字模拟键入至远端（锁屏/密码框可用）…" : "输入文字粘贴至远端（支持中英文）…"
            }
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
        <button
          type="button"
          title={
            touchMode === "trackpad"
              ? "当前：触控板模式（单指移动光标、双击按住拖拽、双指滚动/缩放），点击切换为直触"
              : "当前：直触模式（指哪点哪），点击切换为触控板模式"
          }
          onClick={() => onTouchModeChange(touchMode === "trackpad" ? "direct" : "trackpad")}
          className={`inline-flex items-center gap-1 px-2 py-1 rounded text-[12px] font-medium border shrink-0 transition-colors ${
            touchMode === "trackpad"
              ? "bg-emerald-surface border-emerald-border text-emerald-text dark:bg-online/20 dark:border-online/40 dark:text-online"
              : "bg-light-surface-subtle/80 dark:bg-dark-surface-subtle/80 border-light-border dark:border-dark-border text-light-on-surface dark:text-dark-on-surface"
          }`}
        >
          {touchMode === "trackpad" ? <MousePointer2 className="w-3.5 h-3.5" /> : <Hand className="w-3.5 h-3.5" />}
          <span>{touchMode === "trackpad" ? "触控板" : "直触"}</span>
        </button>

        {zoomScale > 1.01 && (
          <button
            type="button"
            title="点击还原 100% 缩放"
            onClick={onResetZoom}
            className="px-1.5 py-1 rounded text-[11px] font-mono font-medium bg-emerald-surface border border-emerald-border text-emerald-text dark:bg-online/20 dark:border-online/40 dark:text-online shrink-0"
          >
            {zoomScale.toFixed(1)}×
          </button>
        )}

        <div className="w-px h-4 bg-light-border dark:bg-dark-border mx-0.5 shrink-0" />

        {modifiers.map((m) => {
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
          title="读取本地剪贴板并模拟键盘逐字键入（锁屏框/密码框可用）"
          onClick={onTypeClipboard}
          className="inline-flex items-center gap-1 px-2 py-1 rounded text-[12px] font-medium bg-light-surface-subtle/80 dark:bg-dark-surface-subtle/80 border border-light-border dark:border-dark-border text-light-on-surface dark:text-dark-on-surface active:opacity-70 shrink-0"
        >
          <ClipboardType className="w-3.5 h-3.5" />
          <span>键入</span>
        </button>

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
          title="隐藏触控虚拟按键栏（三指轻点画面可再次呼出）"
          onClick={onClose}
          className="p-1.5 rounded text-light-muted-text dark:text-dark-muted-text hover:text-light-on-surface dark:hover:text-dark-on-surface shrink-0"
        >
          <X className="w-3.5 h-3.5" />
        </button>
      </div>
    </div>
  );
}
