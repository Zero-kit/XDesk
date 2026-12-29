import { ArrowLeft, Folder, RefreshCw, Terminal, X } from "lucide-react";
import { useCallback, useEffect, useState, type ReactNode } from "react";
import { tr } from "../../i18n";
import type { HeadlessStatus } from "../../hooks/useHeadlessSession";
import { formatOsName } from "../../lib/deviceOs";
import { openDisplayWindow } from "../../lib/displayWindows";
import { isMacDesktop, localPlatform } from "../../lib/platform";
import { openToolWindow } from "../../lib/toolWindow";
import { remoteTools } from "../../lib/remoteTools";
import type { HeadlessPageProps } from "../../pages/headlessTypes";
import { Button, InlineFeedback, WindowControls } from "../ui";
import { SessionStatusDot } from "./SessionStatusDot";

type ToolNotice = { message: string; duration: number; tone: "success" | "error" };

interface Props extends HeadlessPageProps {
  status: HeadlessStatus;
  remoteOS?: string;
  reconnect?: () => void;
  actions?: ReactNode;
  children: ReactNode;
  toast?: ToolNotice;
  notify?: (message: string) => void;
}

export function useToolToast() {
  const [notice, setNotice] = useState<ToolNotice>();
  const notify = useCallback((message: string, duration = 3000, tone: ToolNotice["tone"] = "error") => {
    setNotice({ message, duration, tone });
  }, []);
  useEffect(() => {
    if (!notice) return;
    const timer = window.setTimeout(() => setNotice(undefined), notice.duration);
    return () => window.clearTimeout(timer);
  }, [notice]);
  return { toast: notice, notify };
}

export function ToolFrame({
  device,
  mode,
  initialTool,
  openDesktop,
  inline,
  returnToStream,
  onClose,
  status,
  remoteOS,
  reconnect,
  actions,
  children,
  toast,
  notify,
}: Props) {
  const windows = mode === "desktop" && localPlatform() === "windows";
  const mac = isMacDesktop(mode);
  const drag = windows || mac || undefined;
  const os = formatOsName(remoteOS || device.os);
  const workspace = initialTool === "workspace";
  const files = initialTool === "files";
  const forward = initialTool === "port_forward";
  const title = tr(forward ? "portForward" : workspace ? "displaysAppsLabel" : files ? "fileManager" : "remoteTerminal");
  const other = tr(files ? "openTerminal" : "fileManager");
  const otherTool = files ? "terminal" : "files";
  const tools = remoteTools(device, device.online === false || device.allow_remote_control === false);
  const Icon = files ? Terminal : Folder;
  useEffect(() => {
    const previous = document.title;
    document.title = device.name + " · " + title + " · XDesk";
    return () => {
      document.title = previous;
    };
  }, [device.name, title]);
  return (
    <div className="h-dvh w-screen flex flex-col overflow-hidden bg-background text-card-foreground text-sm">
      <header
        data-tauri-drag-region={drag}
        className={`min-h-12 py-1.5 flex-wrap shrink-0 pr-3 ${mac ? "pl-[76px]" : "pl-3"} bg-card  border-b border-border  flex items-center gap-2 select-none`}
      >
        <SessionStatusDot status={status} />
        <div data-tauri-drag-region={drag} className="flex-1 min-w-20 leading-tight">
          <div
            data-tauri-drag-region={drag}
            className="truncate text-[13px] font-semibold"
            data-tip={device.name}
            data-tip-truncate
          >
            {device.name}
          </div>
          <div
            data-tauri-drag-region={drag}
            className="text-[11px] truncate text-muted-foreground"
          >
            {title}
            {os && " · " + os}
          </div>
        </div>
        <div data-tauri-drag-region={drag} className="ml-auto flex items-center gap-1.5 flex-wrap">
          {actions}
          {status === "error" && reconnect && (
            <Button variant="secondary" size="xs" onClick={reconnect}>
              <RefreshCw className="size-3" />
              {tr("reconnect")}
            </Button>
          )}
          {!workspace && !forward && (
            <>
              {tools[otherTool] && <Button
                size="xs"
                variant="ghost"
                aria-label={other}
                data-tip={other}
                onClick={() => {
                  void openToolWindow(mode, device, otherTool, { notify });
                }}
              >
                <Icon className="size-4" />
              </Button>}
              <Button
                size="xs"
                variant="secondary"
                onClick={
                  openDesktop ?? (() => void openDisplayWindow(mode, device, {}).catch((e) => notify?.(String(e))))
                }
              >
                {tr("openDesktop")}
              </Button>
            </>
          )}
          {inline && mode === "desktop" && (
            <Button variant="ghost" size="xs" onClick={onClose}>
              <ArrowLeft className="size-4" />{tr(returnToStream ? "backToStream" : "backToDevices")}
            </Button>
          )}
          {windows && <WindowControls onClose={onClose} />}
          {mode === "web" && (
            <Button
              variant="ghost"
              size="xs"
              aria-label={tr("closeWindow")}
              data-tip={tr("closeWindow")}
              onClick={onClose}
            >
              <X className="size-4" />
            </Button>
          )}
        </div>
      </header>
      <main className="relative flex-1 flex flex-col min-h-0">
        {children}
        {toast && (
          <div className="dark pointer-events-none fixed bottom-4 left-1/2 [translate:-50%_0] z-50 w-max max-w-[calc(100%-2rem)] px-3.5 py-1.5 rounded-lg border border-hud-border bg-hud-surface/90 text-xs shadow-md animate-toast-enter">
            <InlineFeedback tone={toast.tone}>{toast.message}</InlineFeedback>
          </div>
        )}
      </main>
    </div>
  );
}
