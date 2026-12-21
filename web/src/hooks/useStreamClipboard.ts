import { useRef, useState } from "react";
import { tr } from "../i18n/index.ts";
import type { ControllerPreferences } from "../lib/prefs";
import type { ClipImageAssembly } from "../lib/streamControl";
import { sendClipboardImagePayload } from "../lib/streamTransfer";

export function useStreamClipboard(
  clipMode: ControllerPreferences["desktopClipboardMode" | "webClipboardMode"],
  sendCtrl: (payload: string) => boolean,
  showToast: (message: string) => void,
) {
  const autoClip = clipMode === "text_only" || clipMode === "text_image" || clipMode === "auto_focus";
  const pendingClip = useRef("");
  const lastSyncedClipRef = useRef("");
  const clipImgAsmRef = useRef<ClipImageAssembly | null>(null);
  const [canReceive, setCanReceive] = useState(false);

  const receiveClipboard = async (text: string) => {
    try {
      await navigator.clipboard.writeText(text);
      lastSyncedClipRef.current = text;
      if (pendingClip.current === text) {
        pendingClip.current = "";
        setCanReceive(false);
      }
      showToast(tr("remoteTextReceived"));
    } catch {
      showToast(tr("clipboardWriteError"));
    }
  };

  const sendClipboardImageFile = (file: Blob) => sendClipboardImagePayload(file, sendCtrl, showToast);

  const sendLocalText = async (type: "clipboard.text" | "input.type") => {
    if (type === "clipboard.text" && clipMode === "off") return;
    try {
      const text = await navigator.clipboard.readText();
      if (!text) return showToast(tr("noTextOnLocalClipboard"));
      if (!sendCtrl(JSON.stringify({ type, text }))) return showToast(tr("controlChannelDisconnected"));
      showToast(tr(type === "clipboard.text" ? "localTextSent" : "typingClipboardContents"));
    } catch {
      showToast(tr("clipboardReadError"));
    }
  };

  return {
    autoClip, pendingClip, clipImgAsmRef, lastSyncedClipRef, canReceive, setCanReceive,
    receiveClipboard, sendClipboardImageFile,
    syncClipboardNow: () => sendLocalText("clipboard.text"),
    typeClipboardNow: () => sendLocalText("input.type"),
  };
}
