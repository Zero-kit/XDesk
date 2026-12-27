import { desktopHostOs } from "./streamHost";
import { tr } from "../../i18n/index.ts";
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
  onPasteText: (text: string, modifier: number) => Promise<boolean>;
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
  onPasteText,
  sendCtrl,
  onClose,
}: TouchControlBarProps) {
  const [latched, setLatched] = useState<number[]>([]);
  const [textOpen, setTextOpen] = useState(false);
  const [textValue, setTextValue] = useState("");
  const [typeDirect, setTypeDirect] = useState(false);
  const [pasting, setPasting] = useState(false);
  const latchedRef = useRef<number[]>([]);
  latchedRef.current = latched;

  const hostOs = desktopHostOs(deviceOs);
  const remoteIsMac = hostOs === "macOS";
  const modifiers = [
    { label: "Ctrl", vk: 0x11 },
    { label: remoteIsMac ? "Opt" : "Alt", vk: 0x12 },
    { label: "Shift", vk: 0x10 },
    { label: remoteIsMac ? "⌘" : hostOs === "Windows" ? "Win" : hostOs === "Linux" ? "Super" : "Meta", vk: 0x5b },
  ] as const;

  const releaseModifiers = () => {
    for (const vk of latchedRef.current) sendCtrl(JSON.stringify({ type: "key", vk, down: false }));
    if (latchedRef.current.length) {
      latchedRef.current = [];
      setLatched([]);
    }
  };
  useEffect(() => {
    if (!visible) return;
    window.addEventListener("blur", releaseModifiers);
    return () => {
      window.removeEventListener("blur", releaseModifiers);
      releaseModifiers();
    };
  }, [visible]);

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
    releaseModifiers();
  };

  const sendSoftKeyboardText = async () => {
    const text = textValue;
    if (!text || pasting) return;
    if (typeDirect) {
      if (sendCtrl(JSON.stringify({ type: "input.type", text }))) setTextValue("");
      return;
    }
    releaseModifiers();
    setPasting(true);
    if (await onPasteText(text, remoteIsMac ? 0x5b : 0x11)) setTextValue("");
    setPasting(false);
  };

  const stopEvents = {
    onClick: (e: React.MouseEvent) => e.stopPropagation(),
    onMouseDown: (e: React.MouseEvent) => e.stopPropagation(),
    onMouseUp: (e: React.MouseEvent) => e.stopPropagation(),
    onMouseMove: (e: React.MouseEvent) => e.stopPropagation(),
    onWheel: (e: React.WheelEvent) => e.stopPropagation(),
    onTouchStart: (e: React.TouchEvent) => e.stopPropagation(),
    onTouchMove: (e: React.TouchEvent) => e.stopPropagation(),
    onTouchEnd: (e: React.TouchEvent) => e.stopPropagation(),
  };

  return (
    <div
      {...stopEvents}
      data-touch-controls
      className="dark stream-controls relative self-center shrink-0 z-30 max-w-[96vw] flex flex-col items-center gap-1.5 pointer-events-none [&>*]:pointer-events-auto cursor-default"
    >
      {textOpen && (
        <div className="w-[min(460px,94vw)] px-2.5 py-1.5 rounded-lg bg-hud-surface/95 backdrop-blur-md border border-hud-border shadow-lg flex items-center gap-1.5 animate-panel-enter">
          <button
            type="button"
            data-tip={
              typeDirect
                ? tr("typingHint")
                : tr("pasteHint")
            }
            disabled={pasting}
            aria-pressed={typeDirect}
            onClick={() => setTypeDirect((v) => !v)}
            className={`h-8 px-2 rounded text-[11px] font-medium border shrink-0 transition-colors ${
              typeDirect
                ? "bg-emerald-surface border-emerald-border text-emerald-text dark:bg-online/20 dark:border-online/40 dark:text-online"
                : "bg-light-surface-subtle/80 dark:bg-dark-surface-subtle/80 border-light-border dark:border-dark-border text-light-muted-text dark:text-dark-muted-text"
            }`}
          >
            {typeDirect ? tr("type") : tr("paste")}
          </button>
          <Input
            autoFocus
            type="text"
            aria-label={tr("keyboard")}
            value={textValue}
            readOnly={pasting}
            onChange={(e) => setTextValue(e.target.value)}
            onKeyDown={(e) => {
              e.stopPropagation();
              if (e.nativeEvent.isComposing || e.nativeEvent.keyCode === 229) return;
              if (e.key === "Enter") {
                e.preventDefault();
                if (e.repeat || pasting) return;
                if (textValue) {
                  void sendSoftKeyboardText();
                } else {
                  tapKey(0x0d);
                }
              } else if (e.key === "Backspace" && !textValue) {
                e.preventDefault();
                tapKey(0x08);
              }
            }}
            placeholder={
              typeDirect ? tr("typingPlaceholder") : tr("pastePlaceholder")
            }
            className="h-8 flex-1 min-w-0 text-[13px]"
          />
          <Button variant="primary" size="xs" onClick={sendSoftKeyboardText} disabled={!textValue || pasting} aria-busy={pasting} className="h-8 px-2.5">
            <Send className="w-3.5 h-3.5" />
            <span>{tr("send")}</span>
          </Button>
          <Button variant="secondary" size="xs" data-tip={tr("backspace")} aria-label={tr("backspace")} onClick={() => tapKey(0x08)} className="h-8 px-2">
            ⌫
          </Button>
        </div>
      )}

      <div className="px-2.5 py-1.5 rounded-xl bg-hud-surface/95 backdrop-blur-md border border-hud-border shadow-lg flex items-center gap-1 overflow-x-auto [scrollbar-width:none] [&::-webkit-scrollbar]:hidden max-w-full">
        <button
          type="button"
          data-tip={
            touchMode === "trackpad"
              ? tr("trackpadHelp")
              : tr("directTouchHelp")
          }
          aria-pressed={touchMode === "trackpad"}
          onClick={() => onTouchModeChange(touchMode === "trackpad" ? "direct" : "trackpad")}
          className={`inline-flex items-center gap-1 px-2 py-1 rounded text-[12px] font-medium border shrink-0 transition-colors ${
            touchMode === "trackpad"
              ? "bg-emerald-surface border-emerald-border text-emerald-text dark:bg-online/20 dark:border-online/40 dark:text-online"
              : "bg-light-surface-subtle/80 dark:bg-dark-surface-subtle/80 border-light-border dark:border-dark-border text-light-on-surface dark:text-dark-on-surface"
          }`}
        >
          {touchMode === "trackpad" ? <MousePointer2 className="w-3.5 h-3.5" /> : <Hand className="w-3.5 h-3.5" />}
          <span>{touchMode === "trackpad" ? tr("trackpad") : tr("directTouch")}</span>
        </button>

        {zoomScale > 1.01 && (
          <button
            type="button"
            data-tip={tr("resetZoomTo100")}
            onClick={onResetZoom}
            className="px-1.5 py-1 rounded text-[11px] font-mono font-medium bg-emerald-surface border border-emerald-border text-emerald-text dark:bg-online/20 dark:border-online/40 dark:text-online shrink-0"
          >
            {zoomScale.toFixed(1)}×
          </button>
        )}

        <div className="w-px h-4 bg-light-border dark:bg-dark-border mx-0.5 shrink-0" />

        {modifiers.map((m) => {
          const active = latched.includes(m.vk);
          const tip = m.label === "⌘" ? tr("commandKey") : undefined;
          return (
            <button
              key={m.label}
              type="button"
              onClick={() => toggleModifier(m.vk)}
              aria-label={tip} data-tip={tip} aria-pressed={active}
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
          aria-label={tr("leftArrow")} data-tip={tr("leftArrow")}
          onClick={() => tapKey(0x25)}
          className="p-1.5 rounded bg-light-surface-subtle/80 dark:bg-dark-surface-subtle/80 border border-light-border dark:border-dark-border text-light-on-surface dark:text-dark-on-surface shrink-0"
        >
          <ArrowLeft className="w-3.5 h-3.5" />
        </button>
        <button
          type="button"
          aria-label={tr("upArrow")} data-tip={tr("upArrow")}
          onClick={() => tapKey(0x26)}
          className="p-1.5 rounded bg-light-surface-subtle/80 dark:bg-dark-surface-subtle/80 border border-light-border dark:border-dark-border text-light-on-surface dark:text-dark-on-surface shrink-0"
        >
          <ArrowUp className="w-3.5 h-3.5" />
        </button>
        <button
          type="button"
          aria-label={tr("downArrow")} data-tip={tr("downArrow")}
          onClick={() => tapKey(0x28)}
          className="p-1.5 rounded bg-light-surface-subtle/80 dark:bg-dark-surface-subtle/80 border border-light-border dark:border-dark-border text-light-on-surface dark:text-dark-on-surface shrink-0"
        >
          <ArrowDown className="w-3.5 h-3.5" />
        </button>
        <button
          type="button"
          aria-label={tr("rightArrow")} data-tip={tr("rightArrow")}
          onClick={() => tapKey(0x27)}
          className="p-1.5 rounded bg-light-surface-subtle/80 dark:bg-dark-surface-subtle/80 border border-light-border dark:border-dark-border text-light-on-surface dark:text-dark-on-surface shrink-0"
        >
          <ArrowRight className="w-3.5 h-3.5" />
        </button>

        <div className="w-px h-4 bg-light-border dark:bg-dark-border mx-0.5 shrink-0" />

        <button
          type="button"
          data-tip={tr("typeClipboardHint")}
          onClick={onTypeClipboard}
          className="inline-flex items-center gap-1 px-2 py-1 rounded text-[12px] font-medium bg-light-surface-subtle/80 dark:bg-dark-surface-subtle/80 border border-light-border dark:border-dark-border text-light-on-surface dark:text-dark-on-surface active:opacity-70 shrink-0"
        >
          <ClipboardType className="w-3.5 h-3.5" />
          <span>{tr("type")}</span>
        </button>

        <button
          type="button"
          aria-expanded={textOpen}
          onClick={() => setTextOpen((open) => !open)}
          className={`inline-flex items-center gap-1 px-2 py-1 rounded text-[12px] font-medium border shrink-0 ${
            textOpen
              ? "bg-emerald-surface border-emerald-border text-emerald-text dark:bg-online/20 dark:border-online/40 dark:text-online"
              : "bg-light-surface-subtle/80 dark:bg-dark-surface-subtle/80 border-light-border dark:border-dark-border text-light-on-surface dark:text-dark-on-surface"
          }`}
        >
          <Keyboard className="w-3.5 h-3.5" />
          <span>{tr("keyboard")}</span>
        </button>

        <button
          type="button"
          data-tip={tr("hideVirtualKeysHint")} aria-label={tr("hideVirtualKeysHint")}
          onClick={onClose}
          className="p-1.5 rounded text-light-muted-text dark:text-dark-muted-text hover:text-light-on-surface dark:hover:text-dark-on-surface shrink-0"
        >
          <X className="w-3.5 h-3.5" />
        </button>
      </div>
    </div>
  );
}
