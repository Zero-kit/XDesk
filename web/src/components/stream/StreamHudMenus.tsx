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

interface ShortcutItem {
  combo: string;
  label: string;
  hint: string;
}

const WIN_SHORTCUT_ITEMS: readonly ShortcutItem[] = [
  { combo: "Ctrl+Alt+Del", label: "Ctrl+Alt+Del", hint: "安全界面" },
  { combo: "Ctrl+Shift+Esc", label: "Ctrl+Shift+Esc", hint: "任务管理器" },
  { combo: "Win", label: "Win", hint: "开始菜单" },
  { combo: "Win+D", label: "Win+D", hint: "显示桌面" },
  { combo: "Alt+Tab", label: "Alt+Tab", hint: "切换窗口" },
  { combo: "PrintScreen", label: "PrintScreen", hint: "截屏" },
];

const MAC_SHORTCUT_ITEMS: readonly ShortcutItem[] = [
  { combo: "Cmd+Space", label: "⌘+Space", hint: "聚焦搜索" },
  { combo: "Cmd+Tab", label: "⌘+Tab", hint: "切换应用" },
  { combo: "Cmd+Option+Esc", label: "⌘+⌥+Esc", hint: "强制退出" },
  { combo: "Ctrl+Cmd+Q", label: "⌃+⌘+Q", hint: "锁定屏幕" },
  { combo: "Cmd+Shift+4", label: "⌘+⇧+4", hint: "区域截屏" },
  { combo: "Cmd+H", label: "⌘+H", hint: "隐藏窗口" },
];

const LINUX_SHORTCUT_ITEMS: readonly ShortcutItem[] = [
  { combo: "Super", label: "Super", hint: "应用概览" },
  { combo: "Super+D", label: "Super+D", hint: "显示桌面" },
  { combo: "Alt+Tab", label: "Alt+Tab", hint: "切换窗口" },
  { combo: "Ctrl+Alt+T", label: "Ctrl+Alt+T", hint: "打开终端" },
  { combo: "PrintScreen", label: "PrintScreen", hint: "截屏" },
];

function shortcutsForOS(deviceOs?: string): readonly ShortcutItem[] {
  const norm = (deviceOs || "").toLowerCase();
  if (norm.includes("mac") || norm.includes("darwin")) return MAC_SHORTCUT_ITEMS;
  if (norm.includes("linux")) return LINUX_SHORTCUT_ITEMS;
  return WIN_SHORTCUT_ITEMS;
}

interface ShortcutsMenuProps {
  menuRef: RefObject<HTMLDivElement>;
  pos: { top: number; left: number };
  deviceOs?: string;
  onSendShortcut: (combo: string) => void;
  onClose: () => void;
}

export function ShortcutsMenu({ menuRef, pos, deviceOs, onSendShortcut, onClose }: ShortcutsMenuProps) {
  const items = shortcutsForOS(deviceOs);
  return (
    <DropdownMenuContent menuRef={menuRef} style={{ top: pos.top, left: pos.left }} className="fixed min-w-[190px]">
      {items.map((item) => (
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
  onClose: () => void;
}

export function DisplaysMenu({
  menuRef,
  pos,
  displays,
  activeDisplayId,
  onSelectDisplay,
  onOpenDisplayWindow,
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
