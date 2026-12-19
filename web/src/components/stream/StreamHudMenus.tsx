import { RefObject } from "react";
import { ExternalLink } from "lucide-react";
import { DropdownMenuContent, DropdownMenuItem, DropdownMenuSeparator } from "../ui";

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
    <DropdownMenuContent menuRef={menuRef} style={{ top: pos.top, left: pos.left }} className="fixed min-w-[190px]">
      {SHORTCUT_ITEMS.map((item) => (
        <DropdownMenuItem
          key={item.combo}
          onClick={() => {
            onSendShortcut(item.combo);
            onClose();
          }}
        >
          <span className="font-mono font-medium">{item.label}</span>
          <span className="text-[11px] text-light-muted-text dark:text-dark-muted-text">{item.hint}</span>
        </DropdownMenuItem>
      ))}
    </DropdownMenuContent>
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
    <DropdownMenuContent menuRef={menuRef} style={{ top: pos.top, left: pos.left }} className="fixed min-w-[220px]">
      {displays.map((d) => {
        const isActive = d.id === activeDisplayId;
        return (
          <div key={d.id} className="flex items-center rounded-sm hover:bg-light-surface-subtle dark:hover:bg-dark-surface-subtle transition-colors">
            <button
              type="button"
              role="menuitem"
              onClick={() => {
                onSelectDisplay(d.id);
                onClose();
              }}
              className={`flex-1 px-2 py-1.5 flex items-center justify-between gap-3 text-left text-[12px] ${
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
                className="p-1.5 mr-0.5 rounded-sm hover:bg-light-surface-subtle dark:hover:bg-dark-surface-subtle text-light-muted-text dark:text-dark-muted-text hover:text-light-on-surface dark:hover:text-dark-on-surface"
              >
                <ExternalLink className="w-3 h-3" />
              </button>
            )}
          </div>
        );
      })}
      {(onMatchResolution || onRestoreResolution) && (
        <>
          <DropdownMenuSeparator />
          <div className="px-1 py-0.5 flex items-center gap-1">
            {onMatchResolution && (
              <button
                type="button"
                onClick={() => {
                  onMatchResolution();
                  onClose();
                }}
                className="flex-1 px-2 py-1 rounded-sm text-[11px] font-medium bg-light-surface-subtle dark:bg-dark-surface-subtle hover:opacity-85 text-light-on-surface dark:text-dark-on-surface"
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
                className="px-2 py-1 rounded-sm text-[11px] text-light-muted-text dark:text-dark-muted-text hover:bg-light-surface-subtle dark:hover:bg-dark-surface-subtle"
              >
                还原
              </button>
            )}
          </div>
        </>
      )}
    </DropdownMenuContent>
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
    <DropdownMenuContent menuRef={menuRef} style={{ top: pos.top, left: pos.left }} className="fixed min-w-[180px]">
      {POWER_ITEMS.map((item, idx) => (
        <div key={item.action}>
          {idx === 2 && <DropdownMenuSeparator />}
          <DropdownMenuItem
            danger={item.danger}
            onClick={() => {
              onPowerAction(item.action);
              onClose();
            }}
          >
            <span>{item.label}</span>
            <span className="text-[11px] text-light-muted-text dark:text-dark-muted-text">{item.hint}</span>
          </DropdownMenuItem>
        </div>
      ))}
    </DropdownMenuContent>
  );
}
