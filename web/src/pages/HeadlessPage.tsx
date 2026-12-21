import { formatOsName } from "../lib/deviceOs";
import { tr } from "../i18n/index.ts";
import { SessionStatusDot } from "../components/headless/SessionStatusDot";
import { lazy, Suspense, useCallback, useEffect, useRef, useState } from "react";
import { Folder, RefreshCw, Terminal as TerminalIcon, X } from "lucide-react";
import type { HeadlessPageProps } from "./headlessTypes";
import { StreamControlPacket } from "../lib/streamControl";
import { TransferTray } from "../components/TransferTray";
import { openDisplayWindow } from "../lib/displayWindows";
import { HeadlessControlPacket, HeadlessMode, useHeadlessSession } from "../hooks/useHeadlessSession";
import { useRemoteFileBrowser } from "../hooks/useRemoteFileBrowser";
import { FileBrowserPanel } from "../components/headless/FileBrowserPanel";
const TerminalPanel = lazy(() => import("../components/headless/TerminalPanel"));
import { Button, WindowControls } from "../components/ui";

import { WorkspacePage } from "./WorkspacePage";

export function HeadlessPage(props: HeadlessPageProps) {
  if (props.initialTool === "workspace") return <WorkspacePage {...props} />;
  return <SessionTools {...props} initialTool={props.initialTool} />;
}

type FileTool = Exclude<HeadlessMode, "workspace">;
function SessionTools({
  mode,
  device,
  initialTool,
  openDesktop,
  onClose,
}: HeadlessPageProps & { initialTool: FileTool }) {
  const [activeTool, setActiveTool] = useState<FileTool>(initialTool);
  const [opened, setOpened] = useState({ files: initialTool === "files", terminal: initialTool === "terminal" });
  const selectTool = (next: FileTool) => {
    if (next === activeTool) return;
    const target = next === "terminal" ? terminal : files;
    if (target.status === "connected") target.sendCtrl(JSON.stringify({ type: "tool.active" }));
    setOpened((prev) => ({ ...prev, [next]: true }));
    setActiveTool(next);
  };
  const [toast, setToast] = useState("");
  const toastTimerRef = useRef<number | null>(null);
  const termListenersRef = useRef(new Set<(pkt: Record<string, unknown>) => void>());
  const sendCtrlRef = useRef<(jsonText: string) => boolean>(() => false);
  const isWindowsDesktop = mode === "desktop" && /windows/i.test(navigator.userAgent);

  const showToast = useCallback((msg: string, durationMs = 3000) => {
    setToast(msg);
    if (toastTimerRef.current !== null) window.clearTimeout(toastTimerRef.current);
    toastTimerRef.current = window.setTimeout(() => setToast(""), durationMs);
  }, []);

  useEffect(() => {
    return () => {
      if (toastTimerRef.current !== null) window.clearTimeout(toastTimerRef.current);
    };
  }, []);

  const bufferRef = useRef<() => number>(() => 0);
  const fs = useRemoteFileBrowser({
    sendCtrl: (t) => sendCtrlRef.current(t),
    buffered: () => bufferRef.current(),
    showToast,
  });

  const handleControlPacket = useCallback(
    (pkt: HeadlessControlPacket) => {
      if (pkt.type === "fs.list.res") {
        fs.handleFSListPacket(pkt as unknown as StreamControlPacket);
      } else if (pkt.type === "fs.mkdir.res" || pkt.type === "fs.delete.res" || pkt.type === "fs.rename.res") {
        fs.handleFSOpPacket(pkt as unknown as StreamControlPacket);
      } else if (pkt.type === "fs.file.start" || pkt.type === "fs.file.chunk" || pkt.type === "fs.file.ack") {
        fs.handleFSFilePacket(pkt as unknown as StreamControlPacket);
      } else if (pkt.type === "file.ack") {
        fs.queue.receive(pkt as StreamControlPacket);
      } else if (pkt.type.startsWith("pty.")) {
        termListenersRef.current.forEach((fn) => fn(pkt));
      }
    },
    [fs, showToast],
  );

  const files = useHeadlessSession({
    enabled: opened.files,
    deviceId: device.id,
    initialMode: "files",
    onControlPacket: handleControlPacket,
  });
  const terminal = useHeadlessSession({
    enabled: opened.terminal,
    deviceId: device.id,
    initialMode: "terminal",
    onControlPacket: handleControlPacket,
  });
  const session = activeTool === "terminal" ? terminal : files;
  sendCtrlRef.current = files.sendCtrl;
  bufferRef.current = files.buffered;

  const loadedFSRef = useRef(false);
  useEffect(() => {
    if (files.status !== "connected") {
      loadedFSRef.current = false;
      fs.resetDownloads();
      return;
    }
    if (activeTool === "files" && !loadedFSRef.current) {
      loadedFSRef.current = true;
      fs.requestFSList(fs.fsPath);
    }
  }, [files.status, activeTool]);

  const subscribeTerminal = useCallback((fn: (pkt: Record<string, unknown>) => void) => {
    termListenersRef.current.add(fn);
    return () => {
      termListenersRef.current.delete(fn);
    };
  }, []);

  const osLabel = formatOsName(session.remoteOS || device.os);

  return (
    <div className="h-screen w-screen flex flex-col overflow-hidden bg-light-background dark:bg-dark-background text-light-on-surface dark:text-dark-on-surface">
      <header
        data-tauri-drag-region={isWindowsDesktop ? true : undefined}
        className="min-h-12 py-1 flex-wrap shrink-0 px-3.5 bg-light-surface dark:bg-dark-surface border-b border-light-border dark:border-dark-border flex items-center justify-between gap-3 select-none"
      >
        <div className="flex items-center gap-2.5 min-w-0">
          <SessionStatusDot status={session.status} />
          <span className="text-[13px] font-semibold truncate" data-tip={device.name} data-tip-truncate>{device.name}</span>
          {osLabel && (
            <span className="px-1.5 py-0.5 rounded bg-light-surface-subtle dark:bg-dark-surface-subtle font-mono text-[10px] text-light-muted-text dark:text-dark-muted-text shrink-0">
              {osLabel}
            </span>
          )}
          <span className="text-[11px] text-light-muted-text dark:text-dark-muted-text hidden sm:inline shrink-0">
            {session.status === "connected"
              ? tr("connected")
              : session.status === "error"
                ? session.error || tr("connectionLost")
                : tr("connectingLabel")}
          </span>
        </div>

        <div className="flex flex-wrap items-center gap-2">
          <div className="inline-flex p-0.5 rounded-md bg-light-surface-subtle dark:bg-dark-surface-subtle border border-light-border dark:border-dark-border">
            <button
              type="button"
              onClick={() => selectTool("files")}
              className={`px-2.5 py-1 rounded text-[12px] font-medium inline-flex items-center gap-1.5 transition-colors ${
                activeTool === "files"
                  ? "bg-light-surface dark:bg-dark-surface text-light-on-surface dark:text-dark-on-surface shadow-sm"
                  : "text-light-muted-text dark:text-dark-muted-text hover:text-light-on-surface dark:hover:text-dark-on-surface"
              }`}
            >
              <Folder className="w-3.5 h-3.5" />
              <span>{tr("fileManager")}</span>
            </button>
            <button
              type="button"
              onClick={() => selectTool("terminal")}
              className={`px-2.5 py-1 rounded text-[12px] font-medium inline-flex items-center gap-1.5 transition-colors ${
                activeTool === "terminal"
                  ? "bg-light-surface dark:bg-dark-surface text-light-on-surface dark:text-dark-on-surface shadow-sm"
                  : "text-light-muted-text dark:text-dark-muted-text hover:text-light-on-surface dark:hover:text-dark-on-surface"
              }`}
            >
              <TerminalIcon className="w-3.5 h-3.5" />
              <span>{tr("remoteTerminal")}</span>
            </button>
          </div>

          {session.status === "error" && (
            <Button variant="secondary" size="xs" onClick={session.reconnect}>
              <RefreshCw className="w-3 h-3" />
              <span>{tr("reconnect")}</span>
            </Button>
          )}

          <Button
            size="xs"
            variant="secondary"
            onClick={openDesktop ?? (() => void openDisplayWindow(mode, device, {}).catch((e) => showToast(String(e))))}
          >
            {tr("openDesktop")}
          </Button>
          {isWindowsDesktop ? (
            <WindowControls />
          ) : (
            <Button
              variant="ghost"
              size="xs"
              data-tip={tr("close")} aria-label={tr("close")}
              className="!p-1.5"
              onClick={() => {
                files.disconnect();
                terminal.disconnect();
                onClose();
              }}
            >
              <X className="w-4 h-4" />
            </Button>
          )}
        </div>
      </header>

      <main className="relative flex-1 flex flex-col min-h-0">
        {opened.files && (
          <div className={activeTool === "files" ? "flex flex-col flex-1 min-h-0" : "hidden"}>
            <FileBrowserPanel
              connected={files.status === "connected"}
              currentPath={fs.fsPath}
              parentPath={fs.fsParent}
              entries={fs.fsEntries}
              error={files.status === "error" ? files.error : fs.fsError}
              loading={fs.fsLoading}
              onNavigate={fs.requestFSList}
              onDownload={fs.handleDownloadRemoteFile}
              onUploadToDir={fs.handleUploadToDir}
              onCreateFolder={fs.handleCreateFolder}
              onRename={fs.handleRenameEntry}
              onDelete={fs.handleDeleteEntry}
            />
          </div>
        )}
        <TransferTray queue={fs.queue} />
        {opened.terminal && (
          <div className={activeTool === "terminal" ? "flex flex-col flex-1 min-h-0" : "hidden"}>
            <Suspense fallback={<div className="flex-1 bg-zinc-950 p-4 text-xs text-zinc-400">{tr("loadingTerminal")}</div>}>
              <TerminalPanel
                active={activeTool === "terminal"}
                connected={terminal.status === "connected"}
                error={terminal.error}
                sendCtrl={terminal.sendCtrl}
                onPacketSubscribe={subscribeTerminal}
              />
            </Suspense>
          </div>
        )}

        {toast && (
          <div className="pointer-events-none fixed bottom-4 left-1/2 -translate-x-1/2 z-50 px-3.5 py-1.5 rounded-full bg-black/80 text-white text-[12px] shadow-lg backdrop-blur-sm">
            {toast}
          </div>
        )}
      </main>
    </div>
  );
}
