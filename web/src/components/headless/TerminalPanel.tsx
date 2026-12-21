import { controlError } from "../../i18n/errors.ts";
import { useLocalizedText } from "../../i18n/useLocalizedText";
import { tr } from "../../i18n/index.ts";
import { useEffect, useRef, useState } from "react";
import { Terminal } from "@xterm/xterm";
import { FitAddon } from "@xterm/addon-fit";
import "@xterm/xterm/css/xterm.css";
import { Button } from "../ui";

interface TerminalPanelProps {
  active: boolean;
  connected: boolean;
  error: string;
  sendCtrl: (text: string) => boolean;
  onPacketSubscribe: (listener: (pkt: Record<string, unknown>) => void) => () => void;
}

export default function TerminalPanel({ active, connected, error, sendCtrl, onPacketSubscribe }: TerminalPanelProps) {
  const host = useRef<HTMLDivElement>(null);
  const interrupt = useRef<() => void>();
  const focus = useRef<() => void>();
  const [generation, restart] = useState(0);
  const [exited, setExited] = useLocalizedText();
  const [shell, setShell] = useState("");

  useEffect(() => {
    const element = host.current;
    if (!connected || !element) return;
    const id = `term_${generation}`;
    const term = new Terminal({
      cursorBlink: true,
      fontFamily: 'Menlo, Consolas, "Liberation Mono", monospace',
      fontSize: 14,
      scrollback: 5000,
      theme: { background: "#09090b", foreground: "#e4e4e7" },
      disableStdin: true,
    });
    const fit = new FitAddon();
    term.loadAddon(fit);
    term.open(element);
    const resize = () => {
      if (element.clientWidth && element.clientHeight) fit.fit();
    };
    focus.current = () => { resize(); term.focus(); };
    resize();
    const observer = new ResizeObserver(resize);
    observer.observe(element);
    setExited("");
    setShell("");
    const send = (type: string, body: object = {}) => sendCtrl(JSON.stringify({ type, id, ...body }));
    const input = term.onData((text) => {
      const bytes = new TextEncoder().encode(text);
      for (let i = 0; i < bytes.length; i += 8192) {
        const data = btoa(String.fromCharCode(...bytes.subarray(i, i + 8192)));
        if (!send("pty.input", { data })) break;
      }
    });
    const size = term.onResize(({ cols, rows }) => send("pty.resize", { cols, rows }));
    let live = true;
    const unsubscribe = onPacketSubscribe((pkt) => {
      if (!live || pkt.id !== id) return;
      if (pkt.type === "pty.opened") {
        term.options.disableStdin = false;
        interrupt.current = () => {
          term.input("\x03", true);
          term.focus();
        };
        setShell(String(pkt.shell || ""));
        if (element.clientWidth) term.focus();
      } else if (pkt.type === "pty.output" && typeof pkt.data === "string") {
        term.write(Uint8Array.from(atob(pkt.data), (c) => c.charCodeAt(0)));
      } else if (pkt.type === "pty.exit") {
        live = false;
        interrupt.current = undefined;
        term.options.disableStdin = true;
        setExited(() => controlError(pkt) || tr("terminalExited", pkt.code ?? 0));
      }
    });
    if (!send("pty.open", { cols: term.cols, rows: term.rows })) setExited(() => tr("terminalConnectionFailed"));
    return () => {
      if (live) send("pty.close");
      unsubscribe();
      input.dispose();
      size.dispose();
      observer.disconnect();
      interrupt.current = undefined;
      focus.current = undefined;
      term.dispose();
    };
  }, [connected, generation, onPacketSubscribe, sendCtrl]);

  useEffect(() => { if (active) focus.current?.(); }, [active]);

  const statusText = error || (!connected ? tr("connectingLabel") : exited || shell || tr("startingTerminal"));
  return (
    <section className="flex flex-1 flex-col min-h-0 bg-zinc-950 text-zinc-200">
      <div className="flex items-center justify-between gap-3 border-b border-zinc-800 px-4 py-2 text-xs text-zinc-300">
        <span className="truncate" data-tip={statusText} data-tip-truncate>{statusText}</span>
        {navigator.maxTouchPoints > 0 && connected && shell && !exited && (
          <Button size="xs" variant="ghost" className="shrink-0 !text-zinc-200 hover:!bg-zinc-800"
            data-tip={tr("interruptCommand")} data-tip-kbd="Ctrl+C" onMouseDown={(e) => e.preventDefault()} onClick={() => interrupt.current?.()}>
            Ctrl+C
          </Button>
        )}
        {connected && exited && (
          <Button size="xs" variant="secondary" onClick={() => restart((n) => n + 1)}>{tr("reopen")}</Button>
        )}
      </div>
      <div ref={host} className="mx-3 mb-2 flex-1 min-h-0 overflow-hidden" />
    </section>
  );
}
