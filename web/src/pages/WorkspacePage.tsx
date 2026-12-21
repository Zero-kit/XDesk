import { tr } from "../i18n/index.ts";
import { SessionStatusDot } from "../components/headless/SessionStatusDot";
import { useEffect, useState } from "react";
import { AppWindow, Gamepad2, Monitor, RefreshCw, X } from "lucide-react";
import type { HeadlessPageProps } from "./headlessTypes";
import { Button, WindowControls } from "../components/ui";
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

export function WorkspacePage({ device, mode, onClose }: HeadlessPageProps) {
  const [catalog, setCatalog] = useState<Catalog>();
  const [launching, setLaunching] = useState(false);
  const [message, setMessage] = useState("");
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
    enabled: true,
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
        setMessage("");
      }
      if (pkt.type === "app.result") {
        setLaunching(false);
        setMessage(String(pkt.message));
      }
    },
  });
  const refresh = () => {
    setMessage(tr("loadingDeviceInformation"));
    if (!sendCtrl(JSON.stringify({ type: "workspace.list" }))) setMessage(tr("connectionInterrupted"));
  };
  useEffect(() => {
    if (status === "connected") refresh();
    else setCatalog(undefined);
  }, [status, sendCtrl]);

  useEffect(() => {
    if (!launching) return;
    const timer = window.setTimeout(() => {
      setLaunching(false);
      setMessage(tr("launchTimeout"));
    }, 15000);
    return () => clearTimeout(timer);
  }, [launching]);
  const launch = (id: string) => {
    const sent = sendCtrl(JSON.stringify({ type: "app.start", id }));
    setLaunching(sent);
    setMessage(sent ? tr("requestingLaunch") : tr("connectionInterrupted"));
  };
  const open = (options: Parameters<typeof openDisplayWindow>[2]) =>
    openDisplayWindow(mode, device, options).catch((e) => setMessage(String(e)));
  const displays = catalog?.displays ?? [];
  const showAll = async () => {
    if (mode === "web") return setGrid(displays);
    for (const [i, d] of displays.entries()) {
      await open({ display: d.id, screenIndex: i, secondary: i !== 0 });
    }
  };
  const isWindowsDesktop = mode === "desktop" && /windows/i.test(navigator.userAgent);
  const tile =
    "flex items-center gap-3 min-w-0 rounded-lg border bg-light-surface dark:bg-dark-surface border-light-border dark:border-dark-border p-4 text-left hover:border-light-border-strong dark:hover:border-dark-border-strong";
  return (
    <main className="h-screen flex flex-col bg-light-background dark:bg-dark-background text-light-on-surface dark:text-dark-on-surface text-sm">
      <header
        data-tauri-drag-region={isWindowsDesktop ? true : undefined}
        className="min-h-12 shrink-0 flex items-center gap-2.5 px-3.5 py-1 bg-light-surface dark:bg-dark-surface border-b border-light-border dark:border-dark-border select-none"
      >
        <SessionStatusDot status={status} />
        <span className="mr-auto min-w-0 text-[13px] font-semibold">
          <span className="block truncate" data-tip={device.name} data-tip-truncate>{device.name}</span>
          <span className="block text-xs font-normal text-light-muted-text dark:text-dark-muted-text">{tr("displaysAppsLabel")}</span>
        </span>
        {grid.length > 0 ? (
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
        )}
        {isWindowsDesktop ? (
          <WindowControls />
        ) : (
          <Button
            variant="ghost"
            size="xs"
            className="!p-1.5 shrink-0"
            data-tip={tr("close")}
            aria-label={tr("close")}
            onClick={onClose}
          >
            <X className="w-4 h-4" />
          </Button>
        )}
      </header>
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
        <div className="overflow-auto px-3 pb-3 sm:px-5 sm:pb-5 settings-page w-full">
          <div
            role="status"
            className="sticky top-0 z-10 shrink-0 py-3 border-b border-light-border dark:border-dark-border bg-light-background dark:bg-dark-background text-xs break-words"
          >
            {status === "error"
              ? error || tr("connectionLost")
              : status === "connecting"
                ? tr("connectingLabel")
                : message || tr("workspaceConnected")}
          </div>
          {catalog && (
            <>
              <div className="flex flex-wrap items-center gap-2">
                <h2 className="mr-auto section-title">{tr("remoteDisplays")}</h2>
                {displays.length > 1 && (
                  <Button variant="primary" onClick={showAll}>
                    {tr("multiView")}
                  </Button>
                )}
                {catalog.extend && <Button onClick={() => open({ extend: true, secondary: true })}>{tr("wirelessDisplay")}</Button>}
                <Button onClick={() => open({})}>{tr("openDesktopLabel")}</Button>
              </div>
              <div className="grid gap-3 sm:grid-cols-2">
                {displays.map((d) => (
                  <button key={d.id} className={tile} onClick={() => open({ display: d.id })}>
                    <Monitor className={tileIcon} size={24} />
                    <span className="min-w-0 truncate" data-tip={displayLabel(d)} data-tip-truncate>
                      {displayLabel(d)} {d.is_main ? tr("primaryLabel") : d.is_virtual ? tr("virtualLabel") : ""}
                      <small className="block text-light-muted-text dark:text-dark-muted-text">
                        {d.width} × {d.height}
                      </small>
                    </span>
                  </button>
                ))}
              </div>
              <p className="secondary-text">
                {mode === "desktop"
                  ? tr("desktopMultiViewHelp")
                  : tr("webMultiViewHelp")}
                {catalog.extend && tr("wirelessDisplayHelp")}
              </p>
              <h2 className="section-title">{tr("appsGames")}</h2>
              <div className="grid gap-3 sm:grid-cols-2">
                {catalog.apps.map((app) => (
                  <button className={tile} key={app.id} disabled={launching} onClick={() => launch(app.id)}>
                    {app.kind === "steam" ? <Gamepad2 className={tileIcon} /> : <AppWindow className={tileIcon} />}
                    <span className="truncate" data-tip={app.name} data-tip-truncate>{app.name}</span>
                    <small className="ml-auto shrink-0 text-light-muted-text dark:text-dark-muted-text">{tr("launch")}</small>
                  </button>
                ))}
              </div>
              {!catalog.apps.length && (
                <p className="secondary-text">{tr("emptyLauncherHelp")}</p>
              )}
            </>
          )}
        </div>
      )}
    </main>
  );
}
