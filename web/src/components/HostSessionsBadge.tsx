import { useCallback, useEffect, useRef, useState, useSyncExternalStore } from "react";
import { X } from "lucide-react";
import { getCurrentWindow } from "@tauri-apps/api/window";
import { Button } from "./ui";
import { tr, languageSnapshot, subscribeLanguage } from "../i18n";
import { invokeTauriStrict } from "../lib/platform";
import { useVisiblePoll } from "../hooks/useVisiblePoll";
import { followBadgeAppearance } from "../lib/badgeAppearance";

type Session = { peer: string; session: string; source: string };

export function HostSessionsBadge() {
  const [sessions, setSessions] = useState<Session[]>([]);
  const [collapsed, setCollapsed] = useState(true);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<"" | "hostSessionActionFailed" | "hostSessionDisconnectFailed">("");
  const gesture = useRef<{ x: number; y: number; dragging: boolean }>();

  useSyncExternalStore(subscribeLanguage, languageSnapshot);
  useEffect(followBadgeAppearance, []);

  const readSessions = useCallback(async (signal: AbortSignal) => {
    try {
      const next = await invokeTauriStrict<Session[]>("list_host_sessions");
      if (!signal.aborted) setSessions(previous => {
        const unchanged = previous.length === next.length && previous.every((item, index) =>
          item.peer === next[index].peer && item.session === next[index].session && item.source === next[index].source);
        return unchanged ? previous : next;
      });
    } catch {
      // Keep the last confirmed sessions during a temporary query failure.
    }
  }, []);
  useVisiblePoll(true, 10_000, readSessions, "xdesk-host-sessions-changed");

  const rows = Math.min(3, sessions.length);
  useEffect(() => {
    if (!collapsed) void invokeTauriStrict("resize_host_session_badge", { collapsed: false, hasError: Boolean(error) }).catch(() => {
      setError("hostSessionActionFailed");
    });
  }, [collapsed, rows, error]);

  const act = async (command: string, args?: Record<string, unknown>) => {
    setBusy(true);
    setError("");
    try {
      await invokeTauriStrict(command, args);
    } catch {
      setError(command === "disconnect_host_session" ? "hostSessionDisconnectFailed" : "hostSessionActionFailed");
      if (command === "disconnect_host_session") setCollapsed(false);
    } finally {
      setBusy(false);
    }
  };

  if (!sessions.length) return null;
  if (collapsed) return (
    <main className="flex h-dvh items-center rounded-full border border-border bg-card/95 px-1.5 text-card-foreground opacity-65 transition-opacity hover:opacity-100 focus-within:opacity-100 dark:border-hud-border dark:bg-hud-surface/95 dark:text-hud-text">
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
        <span className={`truncate ${error ? "text-error-text" : ""}`} role={error ? "alert" : undefined}>{tr(error || "hostSessionControlling")}</span>
        {sessions.length > 1 && <span className="shrink-0 tabular-nums">· {sessions.length}</span>}
      </button>
      <button type="button" aria-label={tr("hostSessionDismiss")} disabled={busy}
        onClick={() => void act("dismiss_host_session_badge")} className="grid size-6 shrink-0 place-items-center rounded-full hover:bg-muted dark:hover:bg-hud-border">
        <X className="size-3.5" aria-hidden />
        <span className="sr-only">{tr("hostSessionDismiss")}</span>
      </button>
    </main>
  );

  return (
    <main className="flex h-dvh flex-col rounded-xl border border-border bg-card/95 px-2.5 text-card-foreground dark:border-hud-border dark:bg-hud-surface/95 dark:text-hud-text">
      <header data-tauri-drag-region className="flex h-10 shrink-0 items-center justify-between gap-2 text-sm">
        <strong data-tauri-drag-region className="truncate font-medium">{tr("hostSessionCount", sessions.length)}</strong>
        <Button size="xs" variant="ghost" aria-expanded onClick={async () => {
          try {
            await invokeTauriStrict("resize_host_session_badge", { collapsed: true });
            setError("");
            setCollapsed(true);
          } catch {
            setError("hostSessionActionFailed");
          }
        }}>{tr("hostSessionCollapse")}</Button>
      </header>
      <ul className="min-h-0 flex-1 divide-y divide-border overflow-y-auto border-y border-border text-xs dark:divide-hud-border dark:border-hud-border">
        {sessions.map(item => <li key={item.session} className="flex min-h-7 items-center justify-between gap-2">
          <span className="min-w-0 truncate">{item.source || tr("hostSessionController")}</span>
          <Button size="xs" variant="danger" disabled={busy} className="shrink-0"
            onClick={() => void act("disconnect_host_session", { peer: item.peer, session: item.session })}>{tr("disconnectLabel")}</Button>
        </li>)}
      </ul>
      {error && <p role="alert" className="flex min-h-7 shrink-0 items-center py-0.5 text-xs text-error-text [overflow-wrap:anywhere]">{tr(error)}</p>}
      <footer className="flex h-10 shrink-0 items-center justify-between gap-2">
        <Button size="xs" variant="ghost" disabled={busy} onClick={() => void act("dismiss_host_session_badge")}>{tr("hostSessionDismiss")}</Button>
        <Button size="xs" variant="ghost" disabled={busy} onClick={() => void act("disable_host_session_badge")}>{tr("hostSessionDisable")}</Button>
      </footer>
    </main>
  );
}
