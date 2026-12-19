import { RefObject } from "react";
import { ExternalLink } from "lucide-react";

export interface RemoteDisplay {
  id: number;
  name: string;
  width: number;
  height: number;
  refresh_rate: number;
  is_main: boolean;
  is_virtual: boolean;
}

const SHORTCUT_ITEMS = [
  { combo: "Ctrl+Alt+Del", label: "Ctrl+Alt+Del", hint: "安全界面" },
  { combo: "Ctrl+Shift+Esc", label: "Ctrl+Shift+Esc", hint: "任务管理器" },
  { combo: "Win", label: "Win", hint: "开始菜单" },
  { combo: "Win+D", label: "Win+D", hint: "显示桌面" },
  { combo: "Alt+Tab", label: "Alt+Tab", hint: "切换窗口" },
  { combo: "PrintScreen", label: "PrintScreen", hint: "截屏" },
] as const;

interface ShortcutsMenuProps {
  menuRef: RefObject<HTMLDivElement>;
  pos: { top: number; left: number };
  onSendShortcut: (combo: string) => void;
  onClose: () => void;
}

export function ShortcutsMenu({ menuRef, pos, onSendShortcut, onClose }: ShortcutsMenuProps) {
  return (
    <div
      ref={menuRef}
      role="menu"
      style={{ top: pos.top, left: pos.left }}
      onClick={(e) => e.stopPropagation()}
      onMouseDown={(e) => e.stopPropagation()}
      onMouseUp={(e) => e.stopPropagation()}
      onMouseMove={(e) => e.stopPropagation()}
      onWheel={(e) => e.stopPropagation()}
      className="fixed z-30 min-w-[180px] py-1 rounded-lg bg-light-surface/95 dark:bg-dark-surface/95 backdrop-blur-md border border-light-border dark:border-dark-border shadow-lg pointer-events-auto cursor-default animate-modal-enter"
    >
      {SHORTCUT_ITEMS.map((item) => (
        <button
          key={item.combo}
          type="button"
          role="menuitem"
          onClick={() => {
            onSendShortcut(item.combo);
            onClose();
          }}
          className="w-full px-3 py-1.5 flex items-center justify-between gap-4 text-left text-[12px] text-light-on-surface dark:text-dark-on-surface hover:bg-light-border/60 dark:hover:bg-dark-border/60 transition-colors"
        >
          <span className="font-mono font-medium">{item.label}</span>
          <span className="text-[11px] text-light-muted-text dark:text-dark-muted-text">{item.hint}</span>
        </button>
      ))}
    </div>
  );
}

interface DisplaysMenuProps {
  menuRef: RefObject<HTMLDivElement>;
  pos: { top: number; left: number };
  displays: RemoteDisplay[];
  activeDisplayId: number | null;
  onSelectDisplay: (id: number) => void;
  onOpenDisplayWindow?: (displayId: number) => void;
  onMatchResolution?: () => void;
  onRestoreResolution?: () => void;
  onClose: () => void;
}

export function DisplaysMenu({
  menuRef,
  pos,
  displays,
  activeDisplayId,
  onSelectDisplay,
  onOpenDisplayWindow,
  onMatchResolution,
  onRestoreResolution,
  onClose,
}: DisplaysMenuProps) {
  return (
    <div
      ref={menuRef}
      role="menu"
      style={{ top: pos.top, left: pos.left }}
      onClick={(e) => e.stopPropagation()}
      onMouseDown={(e) => e.stopPropagation()}
      onMouseUp={(e) => e.stopPropagation()}
      onMouseMove={(e) => e.stopPropagation()}
      onWheel={(e) => e.stopPropagation()}
      className="fixed z-30 min-w-[210px] py-1 rounded-lg bg-light-surface/95 dark:bg-dark-surface/95 backdrop-blur-md border border-light-border dark:border-dark-border shadow-lg pointer-events-auto cursor-default animate-modal-enter"
    >
      {displays.map((d) => {
        const isActive = d.id === activeDisplayId;
        return (
          <div key={d.id} className="flex items-center hover:bg-light-border/60 dark:hover:bg-dark-border/60 transition-colors">
            <button
              type="button"
              role="menuitem"
              onClick={() => {
                onSelectDisplay(d.id);
                onClose();
              }}
              className={`flex-1 px-3 py-1.5 flex items-center justify-between gap-3 text-left text-[12px] ${
                isActive
                  ? "text-light-on-surface dark:text-dark-on-surface font-semibold"
                  : "text-light-muted-text dark:text-dark-muted-text"
              }`}
            >
              <div className="flex items-center gap-1.5 min-w-0">
                <span className={`w-1.5 h-1.5 rounded-full shrink-0 ${isActive ? "bg-online" : "bg-transparent"}`} />
                <span className="truncate" title={d.name}>
                  {d.name}
                </span>
                {d.is_main && (
                  <span className="shrink-0 px-1 py-0.2 rounded bg-light-surface-subtle dark:bg-dark-surface-subtle border border-light-border dark:border-dark-border text-[10px] font-normal">
                    主屏
                  </span>
                )}
                {d.is_virtual && (
                  <span className="shrink-0 px-1 py-0.2 rounded bg-light-surface-subtle dark:bg-dark-surface-subtle border border-light-border dark:border-dark-border text-[10px] font-normal">
                    虚拟
                  </span>
                )}
              </div>
              <span className="font-mono text-[11px] shrink-0 text-light-muted-text dark:text-dark-muted-text">
                {d.width}×{d.height}
                {d.refresh_rate > 0 ? `@${d.refresh_rate}` : ""}
              </span>
            </button>
            {onOpenDisplayWindow && displays.length > 1 && (
              <button
                type="button"
                title="在新窗口打开此显示器（双屏控双屏）"
                onClick={() => {
                  onOpenDisplayWindow(d.id);
                  onClose();
                }}
                className="p-1.5 mr-1 rounded hover:bg-light-border dark:hover:bg-dark-border text-light-muted-text dark:text-dark-muted-text hover:text-light-on-surface dark:hover:text-dark-on-surface"
              >
                <ExternalLink className="w-3 h-3" />
              </button>
            )}
          </div>
        );
      })}
      {(onMatchResolution || onRestoreResolution) && (
        <div className="mt-1 pt-1 px-2 pb-1 border-t border-light-border dark:border-dark-border flex items-center gap-1.5">
          {onMatchResolution && (
            <button
              type="button"
              onClick={() => {
                onMatchResolution();
                onClose();
              }}
              className="flex-1 px-2 py-1 rounded text-[11px] font-medium bg-light-surface-subtle dark:bg-dark-surface-subtle hover:bg-light-border/70 dark:hover:bg-dark-border/70 text-light-on-surface dark:text-dark-on-surface"
            >
              一键匹配本机分辨率
            </button>
          )}
          {onRestoreResolution && (
            <button
              type="button"
              onClick={() => {
                onRestoreResolution();
                onClose();
              }}
              className="px-2 py-1 rounded text-[11px] text-light-muted-text dark:text-dark-muted-text hover:bg-light-border/60 dark:hover:bg-dark-border/60"
            >
              还原
            </button>
          )}
        </div>
      )}
    </div>
  );
}

const POWER_ITEMS = [
  { action: "lock", label: "锁屏", hint: "锁定远端桌面", danger: false },
  { action: "sleep", label: "睡眠", hint: "进入低功耗休眠", danger: false },
  { action: "restart", label: "重启…", hint: "需要二次确认", danger: true },
  { action: "shutdown", label: "关机…", hint: "需要二次确认", danger: true },
] as const;

interface PowerMenuProps {
  menuRef: RefObject<HTMLDivElement>;
  pos: { top: number; left: number };
  onPowerAction: (action: "lock" | "sleep" | "restart" | "shutdown") => void;
  onClose: () => void;
}

export function PowerMenu({ menuRef, pos, onPowerAction, onClose }: PowerMenuProps) {
  return (
    <div
      ref={menuRef}
      role="menu"
      style={{ top: pos.top, left: pos.left }}
      onClick={(e) => e.stopPropagation()}
      onMouseDown={(e) => e.stopPropagation()}
      onMouseUp={(e) => e.stopPropagation()}
      onMouseMove={(e) => e.stopPropagation()}
      onWheel={(e) => e.stopPropagation()}
      className="fixed z-30 min-w-[170px] py-1 rounded-lg bg-light-surface/95 dark:bg-dark-surface/95 backdrop-blur-md border border-light-border dark:border-dark-border shadow-lg pointer-events-auto cursor-default animate-modal-enter"
    >
      {POWER_ITEMS.map((item) => (
        <button
          key={item.action}
          type="button"
          role="menuitem"
          onClick={() => {
            onPowerAction(item.action);
            onClose();
          }}
          className={`w-full px-3 py-1.5 flex items-center justify-between gap-4 text-left text-[12px] hover:bg-light-border/60 dark:hover:bg-dark-border/60 transition-colors ${
            item.danger
              ? "text-error-text dark:text-hud-danger font-medium"
              : "text-light-on-surface dark:text-dark-on-surface"
          }`}
        >
          <span>{item.label}</span>
          <span className="text-[11px] text-light-muted-text dark:text-dark-muted-text">{item.hint}</span>
        </button>
      ))}
    </div>
  );
}
