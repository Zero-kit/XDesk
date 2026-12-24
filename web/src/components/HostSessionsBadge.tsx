import { useEffect, useState } from "react";
import { Button } from "./ui";
import { tr } from "../i18n";
import { invokeTauri, invokeTauriStrict } from "../lib/platform";

type Session = { peer: string; session: string; source: string };

export function HostSessionsBadge() {
  const [sessions, setSessions] = useState<Session[]>([]);
  const [collapsed, setCollapsed] = useState(false);
  const [busy, setBusy] = useState("");
  const [failed, setFailed] = useState(false);
  useEffect(() => {
    let live = true;
    let timer = 0;
    const refresh = async () => {
      const next = await invokeTauri<Session[]>("list_host_sessions");
      if (!live) return;
      setSessions(next ?? []);
      timer = window.setTimeout(refresh, 750);
    };
    void refresh();
    return () => { live = false; window.clearTimeout(timer); };
  }, []);
  const resize = (next: boolean) => {
    setCollapsed(next);
    void invokeTauri("resize_host_session_badge", { collapsed: next });
  };

  return <main className="dark flex h-screen flex-col border border-hud-border bg-hud-surface/95 px-3 text-hud-text">
    <header data-tauri-drag-region className="flex h-[42px] shrink-0 items-center justify-between gap-3 text-sm">
      <span data-tauri-drag-region className="flex min-w-0 flex-1 items-center gap-2">
        <span aria-hidden className="pointer-events-none size-2 shrink-0 rounded-full bg-online" />
        <span className="pointer-events-none truncate">{tr("hostSessionActive")}</span>
      </span>
      <Button size="xs" variant="secondary"
        aria-expanded={!collapsed} aria-controls="host-session-list" onClick={() => resize(!collapsed)}>
        {tr(collapsed ? "hostSessionExpand" : "hostSessionCollapse")}
      </Button>
    </header>
    {!collapsed && <ul id="host-session-list" className="min-h-0 flex-1 space-y-1 overflow-y-auto border-t border-hud-border py-2 text-sm">
      {sessions.map(item => <li key={item.session} className="flex items-center justify-between gap-3">
        <span className="truncate">{item.source || tr("hostSessionController")}</span>
        <Button size="xs" variant="danger" disabled={Boolean(busy)} className="shrink-0"
          onClick={async () => {
            setBusy(item.session);
            setFailed(false);
            try {
              await invokeTauriStrict("disconnect_host_session", { peer: item.peer, session: item.session });
              setSessions(previous => previous.filter(session => session.session !== item.session));
            } catch {
              setFailed(true);
              resize(false);
            } finally {
              setBusy("");
            }
          }}>{tr("disconnectLabel")}</Button>
      </li>)}
    </ul>}
    {failed && !collapsed && <span role="alert" className="shrink-0 pb-2 text-xs text-hud-danger">{tr("hostSessionDisconnectFailed")}</span>}
  </main>;
}
