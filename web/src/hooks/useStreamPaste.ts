import { useRef, type MutableRefObject } from "react";
import { tr } from "../i18n/index.ts";
import { MAX_CLIP_IMAGE, sendClipboardImagePayload } from "../lib/streamImages";

const PASTE_TIMEOUT_MS = 6000;
let sequence = 0;
interface Request {
  id: string;
  modifiers: number[];
  phase: "read" | "image" | "sent";
  deadline: number;
  timer: number;
  fallback?: number;
  text?: string;
  done?: (ok: boolean) => void;
}

// A clipboard write and V must belong to the same live input session.
// Never keep a physical Ctrl/Cmd down while waiting on remote I/O.
export function useStreamPaste(
  sendCtrl: (text: string) => boolean,
  notify: (message: string) => void,
  pressedKeys: Map<string, number>,
  lastSynced: MutableRefObject<string>,
) {
  const current = useRef<Request | null>(null);
  const finish = (req: Request, ok: boolean, error?: string) => {
    if (current.current !== req) return;
    current.current = null;
    window.clearTimeout(req.timer);
    window.clearTimeout(req.fallback);
    req.done?.(ok);
    if (error) notify(error);
  };
  const cancel = () => {
    if (current.current) finish(current.current, false);
  };
  const live = (req: Request) => {
    if (current.current !== req) return false;
    if (document.hidden || !document.hasFocus()) cancel();
    else if (performance.now() >= req.deadline) finish(req, false, tr("pasteUnconfirmed"));
    return current.current === req;
  };
  const start = (modifiers: number[], done?: Request["done"]) => {
    cancel();
    const req: Request = {
      id: "p" + (++sequence).toString(36), modifiers, phase: "read", done,
      deadline: performance.now() + PASTE_TIMEOUT_MS,
      timer: window.setTimeout(() => finish(req, false, tr("pasteUnconfirmed")), PASTE_TIMEOUT_MS),
    };
    current.current = req;
    return req;
  };
  const sendText = (req: Request, text: string) => {
    if (!live(req) || req.phase !== "read") return;
    if (!text) return finish(req, false, tr("clipboardReadError"));
    req.phase = "sent";
    if (!req.done) req.text = text;
    if (!sendCtrl(JSON.stringify({ type: "clipboard.text", text, paste_id: req.id }))) {
      finish(req, false, tr("controlChannelDisconnected"));
    }
  };
  const pasteText = (text: string, modifier: number) =>
    new Promise<boolean>(resolve => sendText(start([modifier], resolve), text));

  const shortcut = async (modifiers: number[]) => {
    const req = start(modifiers);
    let text = "";
    try {
      text = await navigator.clipboard?.readText();
    } catch { /* The browser can still provide a paste event. */ }
    if (!live(req) || req.phase !== "read") return;
    // Prefer the paste event, including images and environments where the
    // clipboard API needs permission. Use the API when no event follows.
    req.fallback = window.setTimeout(() => sendText(req, text), 0);
  };
  const onPaste = (event: ClipboardEvent, allowImages: boolean) => {
    const req = current.current;
    if (req) {
      event.preventDefault();
      if (req.phase !== "read") return;
    }
    const data = event.clipboardData;
    if (allowImages && data) {
      for (const item of Array.from(data.items)) {
        if (!item.type.startsWith("image/")) continue;
        const file = item.getAsFile();
        if (!file || !file.size || file.size > MAX_CLIP_IMAGE) {
          if (req) return finish(req, false, tr("couldNotSendImage"));
          continue;
        }
        if (!req) {
          void sendClipboardImagePayload(file, sendCtrl, notify);
        } else {
          req.phase = "image";
          void sendClipboardImagePayload(file,
            raw => live(req) && sendCtrl(raw),
            message => finish(req, false, message), req.id,
          ).then(() => { if (current.current === req) req.phase = "sent"; });
        }
        return;
      }
    }
    const text = data?.getData("text/plain");
    if (text && req) sendText(req, text);
    else if (text && sendCtrl(JSON.stringify({ type: "clipboard.text", text }))) lastSynced.current = text;
  };
  const onPasteAck = (id: string, ok: boolean) => {
    const req = current.current;
    if (!req || req.id !== id || req.phase !== "sent" || !live(req)) return;
    if (!ok) return finish(req, false, tr("pasteUnconfirmed"));
    if (req.text) lastSynced.current = req.text;
    const held = new Set(pressedKeys.values());
    const extra: number[] = [];
    const key = (vk: number, down: boolean) => sendCtrl(JSON.stringify({ type: "key", vk, down }));
    let sent = true;
    for (const vk of req.modifiers) {
      if (held.has(vk)) continue;
      if (!key(vk, true)) { sent = false; break; }
      extra.push(vk);
    }
    if (sent && key(0x56, true)) sent = key(0x56, false);
    else sent = false;
    for (const vk of extra.reverse()) if (!key(vk, false)) sent = false;
    if (!sent) sendCtrl(JSON.stringify({ type: "input.reset" }));
    finish(req, sent, sent ? undefined : tr("controlChannelDisconnected"));
  };
  return { pending: () => current.current !== null, cancel, shortcut, onPaste, onPasteAck, pasteText };
}
