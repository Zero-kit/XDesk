import { controlError } from "../../i18n/errors.ts";
import { useLocalizedText } from "../../i18n/useLocalizedText";
import { tr } from "../../i18n/index.ts";
import { useEffect, useRef, useState } from "react";
import { Terminal, type ITheme } from "@xterm/xterm";
import { FitAddon } from "@xterm/addon-fit";
import "@xterm/xterm/css/xterm.css";
import { Button } from "../ui";
import { isApplePlatform } from "../../lib/platform";
import { decodeBase64, encodeBase64 } from "../../lib/base64";

const lightANSI = {
  black: "#18181b", red: "#b91c1c", green: "#166534", yellow: "#854d0e",
  blue: "#1d4ed8", magenta: "#9d174d", cyan: "#155e75", white: "#52525b",
  brightBlack: "#71717a", brightRed: "#dc2626", brightGreen: "#047857", brightYellow: "#a16207",
  brightBlue: "#2563eb", brightMagenta: "#a21caf", brightCyan: "#0e7490", brightWhite: "#3f3f46",
} satisfies ITheme;

interface TerminalPanelProps {
  tabId: number;
  active: boolean;
  onShell: (id: number, name: string, exited: boolean) => void;
  connected: boolean;
  error: string;
  sendCtrl: (text: string) => boolean;
  onPacketSubscribe: (id: string, listener: (pkt: Record<string, unknown>) => void) => () => void;
}

export default function TerminalPanel({
  tabId,
  active,
  connected,
  error,
  sendCtrl,
  onPacketSubscribe,
  onShell,
}: TerminalPanelProps) {
  const host = useRef<HTMLDivElement>(null);
  const interrupt = useRef<() => void>();
  const focus = useRef<() => void>();
  const [generation, restart] = useState(0);
  const [exited, setExited] = useLocalizedText();
  const [shell, setShell] = useState("");

  useEffect(() => {
    onShell(tabId, shell, !!exited);
  }, [tabId, shell, exited, onShell]);

  useEffect(() => {
    const element = host.current;
    if (!connected || !element) return;
    const id = `term_${tabId}_${generation}`;
    const terminalTheme = (): ITheme => {
      const style = getComputedStyle(element);
      return {
        ...(element.closest(".dark") ? {} : lightANSI),
        background: style.backgroundColor,
        foreground: style.color,
        cursor: style.color,
        cursorAccent: style.backgroundColor,
        selectionBackground: style.getPropertyValue("--terminal-selection").trim(),
      };
    };
    const term = new Terminal({
      cursorBlink: true,
      fontFamily: getComputedStyle(element).fontFamily,
      fontSize: 14,
      scrollback: 5000,
      theme: terminalTheme(),
      minimumContrastRatio: 4.5,
      disableStdin: true,
    });
    const fit = new FitAddon();
    term.loadAddon(fit);
    term.open(element);
    const resize = () => {
      if (element.clientWidth && element.clientHeight) fit.fit();
    };
    focus.current = () => {
      resize();
      term.focus();
    };
    resize();
    const observer = new ResizeObserver(resize);
    observer.observe(element);
    // Update the renderer in place. Recreating the terminal would close
    // the remote PTY and discard scrollback when the account theme changes.
    const theme = new MutationObserver(() => { term.options.theme = terminalTheme(); });
    theme.observe(document.documentElement, { attributes: true, attributeFilter: ["class"] });
    setExited("");
    setShell("");
    const send = (type: string, body: object = {}) => sendCtrl(JSON.stringify({ type, id, ...body }));
    const input = term.onData((text) => {
      const bytes = new TextEncoder().encode(text);
      for (let i = 0; i < bytes.length; i += 8192) {
        const data = encodeBase64(bytes.subarray(i, i + 8192));
        if (!send("pty.input", { data })) break;
      }
    });
    const size = term.onResize(({ cols, rows }) => send("pty.resize", { cols, rows }));
    let live = true;
    term.attachCustomKeyEventHandler((event) => {
      if (isApplePlatform() || !event.ctrlKey || !event.shiftKey || event.altKey || event.metaKey) {
        return true;
      }
      const key = event.key.toLowerCase();
      const clipboard = navigator.clipboard;
      if (key === "c" && clipboard?.writeText) {
        event.preventDefault();
        if (event.type === "keydown" && term.hasSelection()) {
          void clipboard.writeText(term.getSelection()).catch(() => {});
        }
        return false;
      }
      if (key === "v" && clipboard?.readText) {
        event.preventDefault();
        if (event.type === "keydown" && !event.repeat) {
          void clipboard.readText().then((text) => {
            if (live && !term.options.disableStdin) term.paste(text);
          }).catch(() => {});
        }
        return false;
      }
      return true;
    });
    const unsubscribe = onPacketSubscribe(id, (pkt) => {
      if (!live || pkt.id !== id) return;
      if (pkt.type === "pty.opened") {
        term.options.disableStdin = false;
        interrupt.current = () => {
          term.input("\x03", true);
          term.focus();
        };
        setShell(String(pkt.shell || ""));
        resize();
        send("pty.resize", { cols: term.cols, rows: term.rows });
        if (element.clientWidth) term.focus();
      } else if (pkt.type === "pty.output" && typeof pkt.data === "string") {
        term.write(decodeBase64(pkt.data));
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
      live = false;
      unsubscribe();
      input.dispose();
      size.dispose();
      observer.disconnect();
      theme.disconnect();
      interrupt.current = undefined;
      focus.current = undefined;
      term.dispose();
    };
  }, [connected, generation, tabId, onPacketSubscribe, sendCtrl]);

  useEffect(() => {
    if (!active) return;
    const activate = () => focus.current?.();
    activate();
    window.addEventListener("xdesk:activate-tool", activate);
    return () => window.removeEventListener("xdesk:activate-tool", activate);
  }, [active]);

  const touch = navigator.maxTouchPoints > 0;
  const showStatus = error || !connected || exited || (touch && shell);
  const statusText = error || (!connected ? tr("connectingLabel") : exited || shell);
  return (
    <section className="flex flex-1 flex-col min-h-0 bg-background text-foreground">
      {showStatus && (
        <div className="flex items-center justify-between gap-3 border-b border-border px-3 py-2 text-xs text-muted-foreground">
          <span className={error ? "truncate text-destructive" : "truncate"} role={error ? "alert" : undefined} data-tip={statusText} data-tip-truncate>
            {statusText}
          </span>
          {touch && connected && shell && !exited && (
            <Button
              size="xs"
              variant="ghost"
              className="shrink-0 text-foreground hover:bg-muted"
              data-tip={tr("interruptCommand")}
              data-tip-kbd="Ctrl+C"
              onMouseDown={(e) => e.preventDefault()}
              onClick={() => interrupt.current?.()}
            >
              Ctrl+C
            </Button>
          )}
          {connected && exited && (
            <Button size="xs" variant="secondary" onClick={() => restart((n) => n + 1)}>
              {tr("reopen")}
            </Button>
          )}
        </div>
      )}
      {/* FitAddon measures the full host box, so keep padding outside it. */}
      <div className="flex-1 min-h-0 px-3 pt-2.5 pb-2">
        <div ref={host} className="h-full overflow-hidden bg-background font-mono text-foreground" />
      </div>
    </section>
  );
}
