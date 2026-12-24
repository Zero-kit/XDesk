import { useEffect, useState } from "react";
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
  return <main className="flex h-screen flex-col gap-2 bg-zinc-900/95 px-3 py-2 text-zinc-50">
    <header className="flex items-center justify-between gap-3 text-sm">
      <span className="flex items-center gap-2"><span aria-hidden className="size-2 rounded-full bg-emerald-400" />{tr("hostSessionActive")}</span>
      <button type="button" className="rounded px-2 py-1 hover:bg-white/10"
        aria-expanded={!collapsed} onClick={() => {
          const next = !collapsed;
          setCollapsed(next);
          void invokeTauri("resize_host_session_badge", { collapsed: next });
        }}>
        {tr(collapsed ? "hostSessionExpand" : "hostSessionCollapse")}
      </button>
    </header>
    {!collapsed && <ul className="min-h-0 flex-1 space-y-1 overflow-y-auto text-sm">
      {sessions.map(item => <li key={item.session} className="flex items-center justify-between gap-3">
        <span className="truncate">{item.source || tr("hostSessionController")}</span>
        <button type="button" disabled={Boolean(busy)} className="shrink-0 rounded border border-white/20 px-2 py-1 hover:bg-white/10 disabled:opacity-50"
          onClick={async () => {
            setBusy(item.session);
            setFailed(false);
            try {
              await invokeTauriStrict("disconnect_host_session", { peer: item.peer, session: item.session });
              setSessions(previous => previous.filter(session => session.session !== item.session));
            } catch {
              setFailed(true);
            } finally {
              setBusy("");
            }
          }}>{tr("disconnectLabel")}</button>
      </li>)}
    </ul>}
    {failed && <span role="status" className="text-xs">{tr("hostSessionDisconnectFailed")}</span>}
  </main>;
}
