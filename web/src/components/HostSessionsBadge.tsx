import { useEffect, useRef, useState } from "react";
import { X } from "lucide-react";
import { getCurrentWindow } from "@tauri-apps/api/window";
import { Button } from "./ui";
import { tr } from "../i18n";
import { invokeTauriStrict } from "../lib/platform";
import { applyTheme, getSavedTheme } from "../lib/theme";

type Session = { peer: string; session: string; source: string };

export function HostSessionsBadge() {
  const [sessions, setSessions] = useState<Session[]>([]);
  const [collapsed, setCollapsed] = useState(true);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const gesture = useRef<{ x: number; y: number; dragging: boolean }>();

  useEffect(() => {
    const scheme = window.matchMedia("(prefers-color-scheme: dark)");
    const sync = () => applyTheme(getSavedTheme());
    sync();
    scheme.addEventListener("change", sync);
    window.addEventListener("storage", sync);
    return () => { scheme.removeEventListener("change", sync); window.removeEventListener("storage", sync); };
  }, []);

  useEffect(() => {
    let live = true;
    let timer = 0;
    const refresh = async () => {
      try {
        const next = await invokeTauriStrict<Session[]>("list_host_sessions");
        if (live) setSessions(next);
      } catch {
        // Keep the last confirmed sessions during a temporary query failure.
      } finally {
        if (live) timer = window.setTimeout(refresh, 500);
      }
    };
    void refresh();
    return () => { live = false; window.clearTimeout(timer); };
  }, []);

  const rows = Math.min(3, sessions.length);
  useEffect(() => {
    if (!collapsed) void invokeTauriStrict("resize_host_session_badge", { collapsed: false, hasError: Boolean(error) }).catch(() => {
      setError(tr("hostSessionActionFailed"));
    });
  }, [collapsed, rows, error]);

  const act = async (command: string, args?: Record<string, unknown>) => {
    setBusy(true);
    setError("");
    try {
      await invokeTauriStrict(command, args);
    } catch {
      setError(tr(command === "disconnect_host_session" ? "hostSessionDisconnectFailed" : "hostSessionActionFailed"));
      if (command === "disconnect_host_session") setCollapsed(false);
    } finally {
      setBusy(false);
    }
  };

  if (!sessions.length) return null;
  if (collapsed) return (
    <main className="flex h-dvh items-center rounded-full border border-light-border bg-light-surface/95 px-1.5 text-light-on-surface opacity-65 transition-opacity hover:opacity-100 focus-within:opacity-100 dark:border-hud-border dark:bg-hud-surface/95 dark:text-hud-text">
      <button type="button" aria-expanded={false} aria-label={tr("hostSessionCount", sessions.length)}
        className="flex h-full min-w-0 flex-1 touch-none items-center gap-1.5 rounded-full px-1.5 text-left text-xs"
        onPointerDown={event => {
          if (event.button === 0) gesture.current = { x: event.clientX, y: event.clientY, dragging: false };
        }}
        onPointerMove={event => {
          const start = gesture.current;
          if (!start || start.dragging || !(event.buttons & 1) || Math.hypot(event.clientX - start.x, event.clientY - start.y) < 4) return;
          start.dragging = true;
          void getCurrentWindow().startDragging().catch(() => {});
        }}
        onClick={event => {
          if (event.detail === 0 || !gesture.current?.dragging) setCollapsed(false);
          gesture.current = undefined;
        }}
      >
        <span aria-hidden className={`size-1.5 shrink-0 rounded-full ${error ? "bg-hud-danger" : "bg-online"}`} />
        <span className={`truncate ${error ? "text-error-text dark:text-hud-danger" : ""}`} role={error ? "alert" : undefined}>{error || tr("hostSessionControlling")}</span>
        {sessions.length > 1 && <span className="shrink-0 tabular-nums">· {sessions.length}</span>}
      </button>
      <button type="button" aria-label={tr("hostSessionDismiss")} disabled={busy}
        onClick={() => void act("dismiss_host_session_badge")} className="grid size-6 shrink-0 place-items-center rounded-full hover:bg-light-surface-subtle dark:hover:bg-hud-control">
        <X className="size-3.5" aria-hidden />
        <span className="sr-only">{tr("hostSessionDismiss")}</span>
      </button>
    </main>
  );

  return (
    <main className="flex h-dvh flex-col rounded-xl border border-light-border bg-light-surface/95 px-2.5 text-light-on-surface dark:border-hud-border dark:bg-hud-surface/95 dark:text-hud-text">
      <header data-tauri-drag-region className="flex h-10 shrink-0 items-center justify-between gap-2 text-sm">
        <strong data-tauri-drag-region className="truncate font-medium">{tr("hostSessionCount", sessions.length)}</strong>
        <Button size="xs" variant="ghost" aria-expanded onClick={async () => {
          try {
            await invokeTauriStrict("resize_host_session_badge", { collapsed: true });
            setCollapsed(true);
          } catch {
            setError(tr("hostSessionActionFailed"));
          }
        }}>{tr("hostSessionCollapse")}</Button>
      </header>
      <ul className="min-h-0 flex-1 divide-y divide-light-border overflow-y-auto border-y border-light-border text-xs dark:divide-hud-border dark:border-hud-border">
        {sessions.map(item => <li key={item.session} className="flex h-7 items-center justify-between gap-2">
          <span className="min-w-0 truncate">{item.source || tr("hostSessionController")}</span>
          <Button size="xs" variant="danger" disabled={busy} className="shrink-0"
            onClick={() => void act("disconnect_host_session", { peer: item.peer, session: item.session })}>{tr("disconnectLabel")}</Button>
        </li>)}
      </ul>
      {error && <p role="alert" className="flex h-7 shrink-0 items-center text-xs text-error-text dark:text-hud-danger">{error}</p>}
      <footer className="flex h-10 shrink-0 items-center justify-between gap-2">
        <Button size="xs" variant="ghost" disabled={busy} onClick={() => void act("dismiss_host_session_badge")}>{tr("hostSessionDismiss")}</Button>
        <Button size="xs" variant="ghost" disabled={busy} onClick={() => void act("disable_host_session_badge")}>{tr("hostSessionDisable")}</Button>
      </footer>
    </main>
  );
}
