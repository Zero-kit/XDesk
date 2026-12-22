import { lazy, Suspense, useCallback, useEffect, useRef, useState } from "react";
import { AppWindow, Plus, X } from "lucide-react";
import { tr } from "../i18n";
import { Button, ConfirmDialog, Input } from "../components/ui";
import { ToolFrame, useToolToast } from "../components/headless/ToolFrame";
import { SessionStatusDot } from "../components/headless/SessionStatusDot";
import { useTerminalSession, type TerminalState } from "../hooks/useTerminalSession";
import { useToolClose } from "../hooks/useToolClose";
import { isApplePlatform } from "../lib/platform";
import { openToolWindow } from "../lib/toolWindow";
import type { HeadlessPageProps } from "./headlessTypes";

const tabAction =
  "text-zinc-400 dark:text-zinc-400 hover:bg-zinc-800 dark:hover:bg-zinc-800 hover:text-zinc-100 dark:hover:text-zinc-100";
const TerminalPanel = lazy(() => import("../components/headless/TerminalPanel"));

interface Tab {
  id: number;
  name?: string;
  session?: TerminalState;
}

function TerminalSession({
  id,
  deviceId,
  active,
  report,
}: {
  id: number;
  deviceId: string;
  active: boolean;
  report: (id: number, state: TerminalState) => void;
}) {
  const { status, remoteOS, reconnect, shell, exited, error, sendCtrl, subscribe, onShell } = useTerminalSession(
    deviceId,
    active,
  );
  useEffect(() => {
    report(id, { status, remoteOS, reconnect, shell, exited });
  }, [id, report, status, remoteOS, reconnect, shell, exited]);
  return (
    <div
      role="tabpanel"
      id={`shell-${id}`}
      aria-labelledby={`tab-${id}`}
      hidden={!active}
      className={active ? "flex flex-1 flex-col min-h-0" : "hidden"}
    >
      <Suspense fallback={<div className="flex-1 bg-zinc-950 text-zinc-400 text-xs p-4">{tr("loadingTerminal")}</div>}>
        <TerminalPanel
          active={active}
          connected={status === "connected"}
          error={error}
          sendCtrl={sendCtrl}
          onPacketSubscribe={subscribe}
          onShell={onShell}
        />
      </Suspense>
    </div>
  );
}

export function TerminalPage(props: HeadlessPageProps) {
  const { mode, device } = props;
  const notice = useToolToast();
  const [tabs, setTabs] = useState<Tab[]>([{ id: 1 }]);
  const [active, select] = useState(1);
  const [editing, edit] = useState<number>();
  const next = useRef(2);
  const dragging = useRef<number>();
  const selected = tabs.find((t) => t.id === active)!;
  const session = selected.session;
  const running = tabs.filter((t) => t.session?.status === "connected" && !t.session.exited).length;
  const close = useToolClose(running > 0, props.onClose);
  const apple = isApplePlatform();
  const mod = apple ? "⌘" : "Ctrl+Shift+";

  const report = useCallback((id: number, session: TerminalState) => {
    setTabs((list) => list.map((tab) => (tab.id === id ? { ...tab, session } : tab)));
  }, []);
  const add = () => {
    const id = next.current++;
    setTabs((list) => [...list, { id }]);
    select(id);
  };
  const openWindow = () => {
    void openToolWindow(mode, device, "terminal", { newWindow: true, notify: notice.notify });
  };
  const remove = (id: number) => {
    if (tabs.length === 1) return close.request();
    const index = tabs.findIndex((t) => t.id === id);
    if (active === id) select((tabs[index + 1] ?? tabs[index - 1]).id);
    setTabs((list) => list.filter((t) => t.id !== id));
  };
  const rename = (id: number, input: string) => {
    setTabs((list) => list.map((t) => (t.id === id ? { ...t, name: input.trim() || undefined } : t)));
    edit(undefined);
  };
  const move = (from: number, to: number) => {
    if (from === to) return;
    setTabs((list) => {
      const result = [...list];
      const i = list.findIndex((t) => t.id === from);
      const j = list.findIndex((t) => t.id === to);
      if (i < 0 || j < 0) return list;
      result.splice(j, 0, ...result.splice(i, 1));
      return result;
    });
  };
  useEffect(() => {
    document.getElementById(`tab-${active}`)?.scrollIntoView({ block: "nearest", inline: "nearest" });
  }, [active, editing]);
  useEffect(() => {
    if (!editing && !close.confirming) window.dispatchEvent(new Event("xdesk:activate-tool"));
  }, [editing, close.confirming, active]);

  useEffect(() => {
    const key = (event: KeyboardEvent) => {
      if (close.confirming) {
        if (event.target instanceof Element && event.target.closest(".xterm")) {
          event.preventDefault();
          event.stopPropagation();
          if (event.key === "Escape") close.cancel();
        }
        return;
      }
      if (event.isComposing || event.keyCode === 229 || editing || event.altKey) return;
      const k = event.key.toLowerCase();
      // Plain Ctrl combinations belong to the remote shell on every platform.
      const shortcut = apple
        ? event.metaKey && !event.ctrlKey && !event.shiftKey
        : event.ctrlKey && event.shiftKey && !event.metaKey;
      if (!shortcut || !["t", "n", "w"].includes(k)) return;
      event.preventDefault();
      event.stopPropagation();
      if (event.repeat) return;
      if (k === "t") add();
      else if (k === "n") openWindow();
      else remove(active);
    };
    window.addEventListener("keydown", key, true);
    return () => window.removeEventListener("keydown", key, true);
  });

  return (
    <ToolFrame
      {...props}
      {...notice}
      onClose={close.request}
      status={session?.status ?? "connecting"}
      reconnect={session?.reconnect}
      remoteOS={session?.remoteOS}
    >
      <div className="flex items-center gap-1 px-2 py-1 bg-light-surface-subtle dark:bg-dark-surface-subtle border-b border-light-border dark:border-dark-border shrink-0">
        <div
          role="tablist"
          aria-label={tr("terminalTabs")}
          className="flex min-w-0 gap-1 overflow-x-auto [scrollbar-width:none] [&::-webkit-scrollbar]:hidden"
        >
          {tabs.map(({ id, name, session: state }, index) => {
            const label = name || (state?.shell?.split(/[\\/]/).pop() || tr("terminal")) + " " + id;
            const shell = state?.shell;
            const showShell = shell && (name || /[\\/]/.test(shell));
            return (
              <div
                key={id}
                draggable={!editing}
                onDragStart={(e) => {
                  dragging.current = id;
                  e.dataTransfer.setData("text/plain", label);
                  e.dataTransfer.effectAllowed = "move";
                }}
                onDragEnd={() => {
                  dragging.current = undefined;
                }}
                onDragOver={(e) => {
                  if (dragging.current) e.preventDefault();
                }}
                onDrop={(e) => {
                  e.preventDefault();
                  if (dragging.current) move(dragging.current, id);
                  dragging.current = undefined;
                }}
                className={`shrink-0 flex items-center rounded-md pl-2 pr-1 gap-1 text-xs h-8 ${active === id ? "bg-light-surface dark:bg-dark-surface text-light-on-surface dark:text-dark-on-surface shadow-sm" : "text-light-muted-text dark:text-dark-muted-text hover:text-light-on-surface dark:hover:text-dark-on-surface"}`}
              >
                {state?.exited ? (
                  <span className="size-2 rounded-full bg-light-muted-text dark:bg-dark-muted-text" />
                ) : state?.status !== "connected" ? (
                  <SessionStatusDot status={state?.status ?? "connecting"} />
                ) : null}
                {editing === id ? (
                  <Input
                    autoFocus
                    className="w-32 h-6 px-1.5 py-0 text-xs"
                    defaultValue={label}
                    maxLength={64}
                    aria-label={tr("renameTerminalTab")}
                    onFocus={(e) => e.target.select()}
                    onBlur={(e) => rename(id, e.currentTarget.value)}
                    onKeyDown={(e) => {
                      if (e.nativeEvent.isComposing || e.nativeEvent.keyCode === 229) return;
                      if (e.key === "Enter") e.currentTarget.blur();
                      if (e.key === "Escape") {
                        e.currentTarget.value = name ?? "";
                        e.currentTarget.blur();
                      }
                    }}
                  />
                ) : (
                  <button
                    role="tab"
                    id={`tab-${id}`}
                    aria-selected={active === id}
                    aria-controls={`shell-${id}`}
                    tabIndex={active === id ? 0 : -1}
                    onClick={() => select(id)}
                    onDoubleClick={() => edit(id)}
                    onKeyDown={(e) => {
                      if (e.key === "F2") edit(id);
                      if (e.key === "ArrowLeft" || e.key === "ArrowRight") {
                        e.preventDefault();
                        const target = tabs[(index + (e.key === "ArrowLeft" ? -1 : 1) + tabs.length) % tabs.length];
                        select(target.id);
                        document.getElementById(`tab-${target.id}`)?.focus();
                      }
                    }}
                    className="h-full max-w-36 truncate px-1"
                    data-tip={showShell ? label + " · " + shell : label}
                    data-tip-truncate={showShell ? undefined : true}
                  >
                    {label}
                  </button>
                )}
                <Button
                  size="xs"
                  variant="ghost"
                  className={`${tabAction} p-1 h-6`}
                  data-tip={tr("closeTerminalTab")}
                  data-tip-kbd={active === id ? mod + "W" : undefined}
                  aria-label={tr("closeTerminalTab") + " " + label}
                  onClick={() => remove(id)}
                >
                  <X size={13} />
                </Button>
              </div>
            );
          })}
        </div>
        <Button
          size="xs"
          variant="ghost"
          className={`${tabAction} px-1.5`}
          aria-label={tr("newTerminalTab")}
          data-tip={tr("newTerminalTab")}
          data-tip-kbd={mod + "T"}
          onClick={add}
        >
          <Plus size={16} />
        </Button>
        <Button
          size="xs"
          variant="ghost"
          className={`${tabAction} px-1.5 ml-auto`}
          aria-label={tr("newTerminalWindow")}
          data-tip={tr("newTerminalWindow")}
          data-tip-kbd={mod + "N"}
          onClick={openWindow}
        >
          <AppWindow size={16} />
        </Button>
      </div>
      {tabs.map(({ id }) => (
        <TerminalSession key={id} id={id} deviceId={device.id} active={active === id} report={report} />
      ))}
      <ConfirmDialog
        open={close.confirming}
        title={tr("closeWindow")}
        description={tr("terminalCloseWarning", running)}
        danger
        confirmLabel={tr("closeWindow")}
        onCancel={close.cancel}
        onConfirm={close.finish}
      />
    </ToolFrame>
  );
}
