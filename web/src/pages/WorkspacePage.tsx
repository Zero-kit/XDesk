import { tr } from "../i18n/index.ts";
import { ToolFrame } from "../components/headless/ToolFrame";
import { useEffect, useRef, useState } from "react";
import { AppWindow, Gamepad2, Monitor, RefreshCw } from "lucide-react";
import type { HeadlessPageProps } from "./headlessTypes";
import { Badge, Button } from "../components/ui";
import { useHeadlessSession } from "../hooks/useHeadlessSession";
import { displayLabel, openDisplayWindow, streamUrl, type RemoteDisplay } from "../lib/displayWindows";

const tileIcon = "shrink-0 text-light-muted-text dark:text-dark-muted-text";

interface AppEntry {
  id: string;
  name: string;
  kind: "app" | "steam";
}
interface Catalog {
  displays: RemoteDisplay[];
  apps: AppEntry[];
  extend: boolean;
}

export function WorkspacePage(props: HeadlessPageProps) {
  const { device, mode } = props;
  const [catalog, setCatalog] = useState<Catalog>();
  const [launching, setLaunching] = useState(false);
  const [launchAccepted, setLaunchAccepted] = useState(false);
  const pendingLaunch = useRef<string | null>(null);
  const [notice, setNotice] = useState<{ text: string; tone: "progress" | "success" | "error" }>();
  const [grid, setGrid] = useState<RemoteDisplay[]>([]);
  useEffect(() => {
    const closeFrame = (e: MessageEvent) => {
      if (e.origin !== location.origin || e.data !== "xdesk.stream.closed") return;
      const frame = Array.from(document.querySelectorAll("iframe")).find((f) => f.contentWindow === e.source);
      if (frame) setGrid((prev) => prev.filter((d) => d.id !== Number(frame.dataset.display)));
    };
    window.addEventListener("message", closeFrame);
    return () => window.removeEventListener("message", closeFrame);
  }, []);
  const { status, error, sendCtrl, reconnect } = useHeadlessSession({
    deviceId: device.id,
    initialMode: "workspace",
    onControlPacket(pkt) {
      if (pkt.type === "workspace.list") {
        const displays = Array.isArray(pkt.displays) ? pkt.displays : [];
        setCatalog({
          displays: displays.slice().sort((a, b) => Number(b.is_main) - Number(a.is_main)),
          apps: Array.isArray(pkt.apps) ? pkt.apps : [],
          extend: pkt.extend === true,
        });
        setNotice(undefined);
      }
      if (pkt.type === "app.result") {
        if (pkt.id !== pendingLaunch.current) return;
        pendingLaunch.current = null;
        setLaunching(false);
        setNotice({ text: String(pkt.message ?? ""), tone: pkt.ok === true ? "success" : "error" });
        setLaunchAccepted(pkt.ok === true);
        if (pkt.ok === true && props.returnToStream) props.onClose();
      }
    },
  });
  const refresh = () => {
    setLaunchAccepted(false);
    setNotice({ text: tr("loadingDeviceInformation"), tone: "progress" });
    if (!sendCtrl(JSON.stringify({ type: "workspace.list" }))) setNotice({ text: tr("connectionInterrupted"), tone: "error" });
  };
  useEffect(() => {
    if (status === "connected") refresh();
    else {
      setCatalog(undefined);
      pendingLaunch.current = null;
      setLaunching(false);
      setLaunchAccepted(false);
    }
  }, [status, sendCtrl]);

  useEffect(() => {
    if (!launching) return;
    const timer = window.setTimeout(() => {
      pendingLaunch.current = null;
      setLaunching(false);
      setNotice({ text: tr("launchTimeout"), tone: "error" });
    }, 15000);
    return () => clearTimeout(timer);
  }, [launching]);
  const launch = (id: string) => {
    pendingLaunch.current = id;
    setLaunching(true);
    setLaunchAccepted(false);
    setNotice({ text: tr("requestingLaunch"), tone: "progress" });
    if (!sendCtrl(JSON.stringify({ type: "app.start", id }))) {
      pendingLaunch.current = null;
      setLaunching(false);
      setNotice({ text: tr("connectionInterrupted"), tone: "error" });
    }
  };
  const open = (options: Parameters<typeof openDisplayWindow>[2]) => {
    setNotice(undefined);
    return openDisplayWindow(mode, device, options).then(() => true, (e) => {
      setNotice({ text: String(e), tone: "error" });
      return false;
    });
  };
  const displays = catalog?.displays ?? [];
  const openDesktop = props.openDesktop ?? (() => void open({}));
  const showAll = async () => {
    if (mode === "web") return setGrid(displays);
    for (const [i, d] of displays.entries()) {
      if (d.is_main && props.openDesktop) continue;
      if (!(await open({ display: d.id, screenIndex: i, secondary: !d.is_main }))) return;
    }
    if (props.openDesktop && displays.some(d => d.is_main)) props.openDesktop();
  };

  const tile =
    "flex items-center gap-3 min-w-0 rounded-xl border bg-light-surface dark:bg-dark-surface border-light-border dark:border-dark-border p-4 text-left transition-colors hover:border-light-border-strong dark:hover:border-dark-border-strong disabled:cursor-default disabled:opacity-60";
  return (
    <ToolFrame
      {...props}
      status={status}
      actions={
        grid.length > 0 ? (
          <Button size="xs" onClick={() => setGrid([])}>
            {tr("endMultiView")}
          </Button>
        ) : (
          <Button
            size="xs"
            className="shrink-0"
            disabled={status === "connecting"}
            onClick={() => (status === "connected" ? refresh() : reconnect())}
          >
            <RefreshCw size={14} /> {status === "error" ? tr("reconnect") : tr("refresh")}
          </Button>
        )
      }
    >
      {grid.length > 0 ? (
        <div
          className="grid flex-1 min-h-0 bg-black gap-1 auto-rows-fr"
          style={{ gridTemplateColumns: `repeat(${Math.ceil(Math.sqrt(grid.length))}, minmax(0,1fr))` }}
        >
          {grid.map((d) => (
            <iframe
              data-display={d.id}
              className="w-full h-full border-0"
              key={d.id}
              title={displayLabel(d)}
              src={streamUrl(device, { display: d.id, secondary: !d.is_main })}
              allow="autoplay; fullscreen"
            />
          ))}
        </div>
      ) : (
        <div className="min-h-0 flex-1 overflow-auto px-3 pb-3 sm:px-5 sm:pb-5">
          <div className="settings-page">
            {(status !== "connected" || !!notice?.text || launchAccepted) && (
              <div
                className="sticky top-0 z-10 flex items-center gap-2 py-3 border-b border-light-border dark:border-dark-border bg-light-background dark:bg-dark-background text-xs break-words"
              >
                <span role={status === "error" || notice?.tone === "error" ? "alert" : "status"} className={`min-w-0 flex-1 [overflow-wrap:anywhere] ${status === "error" || notice?.tone === "error" ? "text-error-text dark:text-hud-danger" : notice?.tone === "success" ? "text-emerald-text dark:text-online" : "text-light-muted-text dark:text-dark-muted-text"}`}>
                  {status === "error"
                    ? error || tr("connectionLost")
                    : status === "connecting"
                      ? tr("connectingLabel")
                      : notice?.text}
                </span>
                {status === "connected" && launchAccepted && !props.returnToStream && (
                  <Button size="xs" variant="primary" onClick={openDesktop}>{tr("openDesktopLabel")}</Button>
                )}
              </div>
            )}
            {catalog && (
              <>
                <div className="flex flex-wrap items-center gap-2 first:mt-3 sm:first:mt-5">
                  <h2 className="mr-auto section-title">{tr("remoteDisplays")}</h2>
                  {displays.length > 1 && (
                    <Button variant="primary" onClick={showAll}>
                      {tr("multiView")}
                    </Button>
                  )}
                  {catalog.extend && (
                    <Button variant="secondary" onClick={() => open({ extend: true, secondary: true })}>{tr("wirelessDisplayNewWindow")}</Button>
                  )}
                  <Button variant={displays.length > 1 ? "secondary" : "primary"} onClick={openDesktop}>{tr("openDesktopLabel")}</Button>
                </div>
                <div className="grid gap-3 sm:grid-cols-2">
                  {displays.map((d) => {
                    const openPrimary = mode === "desktop" && d.is_main ? props.openDesktop : undefined;
                    const action = openPrimary
                      ? tr(props.returnToStream ? "backToStream" : "openDesktopLabel")
                      : tr("openDisplayInNewWindow");
                    return (
                      <button type="button" key={d.id} className={tile} disabled={status !== "connected"} onClick={openPrimary ?? (() => void open({ display: d.id, secondary: !d.is_main }))}>
                        <Monitor className={tileIcon} size={24} />
                        <span className="min-w-0 flex-1">
                          <span className="flex items-center gap-1.5">
                            <span className="truncate" data-tip={displayLabel(d)} data-tip-truncate>{displayLabel(d)}</span>
                            {(d.is_main || d.is_virtual) && (
                              <Badge className="shrink-0">{tr(d.is_main ? "primary" : "virtualLabel")}</Badge>
                            )}
                          </span>
                          <span className="mt-1 flex flex-wrap items-center gap-x-2 text-muted-foreground">
                            <small className="font-mono tabular-nums">{d.width} × {d.height}</small>
                            <small className="ml-auto text-right">{action}</small>
                          </span>
                        </span>
                      </button>
                    );
                  })}
                </div>
                <p className="secondary-text">
                  {mode === "desktop" ? tr("desktopMultiViewHelp") : tr("webMultiViewHelp")}
                  {catalog.extend && <> {tr("wirelessDisplayHelp")}</>}
                </p>
                <h2 className="section-title">{tr("appsGames")}</h2>
                <div className="grid gap-3 sm:grid-cols-2">
                  {catalog.apps.map((app) => (
                    <button type="button" className={tile} key={app.id} disabled={launching || status !== "connected"} onClick={() => launch(app.id)}>
                      {app.kind === "steam" ? <Gamepad2 className={tileIcon} /> : <AppWindow className={tileIcon} />}
                      <span className="truncate" data-tip={app.name} data-tip-truncate>
                        {app.name}
                      </span>
                      <small className="ml-auto shrink-0 text-light-muted-text dark:text-dark-muted-text">
                        {tr("launch")}
                      </small>
                    </button>
                  ))}
                </div>
                {!catalog.apps.length && <p className="secondary-text">{tr("emptyLauncherHelp")}</p>}
              </>
            )}
          </div>
        </div>
      )}
    </ToolFrame>
  );
}
