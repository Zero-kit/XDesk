import { isMacOs } from "../../lib/deviceOs";
import { tr } from "../../i18n/index.ts";
import { RefObject } from "react";
import { ExternalLink } from "lucide-react";
import { DropdownMenuContent, DropdownMenuItem, DropdownMenuSeparator } from "../ui";

import { displayLabel, type RemoteDisplay } from "../../lib/displayWindows";

interface ShortcutItem {
  combo: string;
  label: string;
  hint: string;
}

const WIN_SHORTCUT_ITEMS: readonly ShortcutItem[] = [
  { combo: "Ctrl+Alt+Del", label: "Ctrl+Alt+Del", get hint() { return tr("securityScreen"); } },
  { combo: "Ctrl+Shift+Esc", label: "Ctrl+Shift+Esc", get hint() { return tr("taskManager"); } },
  { combo: "Win", label: "Win", get hint() { return tr("startMenu"); } },
  { combo: "Win+D", label: "Win+D", get hint() { return tr("showDesktop"); } },
  { combo: "Alt+Tab", label: "Alt+Tab", get hint() { return tr("switchWindows"); } },
  { combo: "PrintScreen", label: "PrintScreen", get hint() { return tr("captureScreen"); } },
];

const MAC_SHORTCUT_ITEMS: readonly ShortcutItem[] = [
  { combo: "Cmd+Space", label: "⌘+Space", get hint() { return tr("spotlight"); } },
  { combo: "Cmd+Tab", label: "⌘+Tab", get hint() { return tr("switchApps"); } },
  { combo: "Cmd+Option+Esc", label: "⌘+⌥+Esc", get hint() { return tr("forceQuit"); } },
  { combo: "Ctrl+Cmd+Q", label: "⌃+⌘+Q", get hint() { return tr("lockScreen"); } },
  { combo: "Cmd+Shift+4", label: "⌘+⇧+4", get hint() { return tr("captureArea"); } },
  { combo: "Cmd+H", label: "⌘+H", get hint() { return tr("hideWindow"); } },
];

const LINUX_SHORTCUT_ITEMS: readonly ShortcutItem[] = [
  { combo: "Super", label: "Super", get hint() { return tr("appOverview"); } },
  { combo: "Super+D", label: "Super+D", get hint() { return tr("showDesktop"); } },
  { combo: "Alt+Tab", label: "Alt+Tab", get hint() { return tr("switchWindows"); } },
  { combo: "Ctrl+Alt+T", label: "Ctrl+Alt+T", get hint() { return tr("openTerminal"); } },
  { combo: "PrintScreen", label: "PrintScreen", get hint() { return tr("captureScreen"); } },
];

function shortcutsForOS(deviceOs?: string): readonly ShortcutItem[] {
  const norm = (deviceOs || "").toLowerCase();
  if (isMacOs(deviceOs)) return MAC_SHORTCUT_ITEMS;
  if (norm.includes("linux")) return LINUX_SHORTCUT_ITEMS;
  return WIN_SHORTCUT_ITEMS;
}

interface ShortcutsMenuProps {
  menuRef: RefObject<HTMLDivElement>;
  deviceOs?: string;
  onSendShortcut: (combo: string) => void;
  onClose: () => void;
}

export function ShortcutsMenu({ menuRef, deviceOs, onSendShortcut, onClose }: ShortcutsMenuProps) {
  const items = shortcutsForOS(deviceOs);
  return (
    <DropdownMenuContent menuRef={menuRef} className="stream-controls fixed min-w-[190px]">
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
  displays: RemoteDisplay[];
  activeDisplayId: number | null;
  onSelectDisplay: (id: number) => void;
  onOpenDisplayWindow?: (displayId: number) => void;
  onClose: () => void;
}

export function DisplaysMenu({
  menuRef,
  displays,
  activeDisplayId,
  onSelectDisplay,
  onOpenDisplayWindow,
  onClose,
}: DisplaysMenuProps) {
  return (
    <DropdownMenuContent menuRef={menuRef} className="stream-controls fixed min-w-[220px] max-w-[calc(100vw-16px)]">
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
              className={`min-w-0 flex-1 px-2 py-1.5 flex flex-wrap items-center justify-between gap-x-3 gap-y-1 text-left text-[12px] ${
                isActive
                  ? "text-light-on-surface dark:text-dark-on-surface font-semibold"
                  : "text-light-muted-text dark:text-dark-muted-text"
              }`}
            >
              <div className="flex items-center gap-1.5 min-w-0">
                <span className={`w-1.5 h-1.5 rounded-full shrink-0 ${isActive ? "bg-online" : "bg-transparent"}`} />
                <span className="truncate" data-tip={displayLabel(d)} data-tip-truncate>
                  {displayLabel(d)}
                </span>
                {d.is_main && (
                  <span className="shrink-0 px-1 py-px rounded bg-light-surface-subtle dark:bg-dark-surface-subtle border border-light-border dark:border-dark-border text-[10px] font-normal">
                    {tr("primary")}
                  </span>
                )}
                {d.is_virtual && (
                  <span className="shrink-0 px-1 py-px rounded bg-light-surface-subtle dark:bg-dark-surface-subtle border border-light-border dark:border-dark-border text-[10px] font-normal">
                    {tr("virtual")}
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
                data-tip={tr("openDisplayHint")} aria-label={tr("openDisplayHint")}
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
  { action: "lock", get label() { return tr("lock"); }, get hint() { return tr("lockRemoteDesktop"); }, danger: false },
  { action: "sleep", get label() { return tr("sleep"); }, get hint() { return tr("enterLowPowerMode"); }, danger: false },
  { action: "restart", get label() { return tr("restartLabel"); }, get hint() { return tr("confirmationRequired"); }, danger: true },
  { action: "shutdown", get label() { return tr("shutDownLabel"); }, get hint() { return tr("confirmationRequired"); }, danger: true },
] as const;

interface PowerMenuProps {
  menuRef: RefObject<HTMLDivElement>;
  onPowerAction: (action: "lock" | "sleep" | "restart" | "shutdown") => void;
  onClose: () => void;
}

export function PowerMenu({ menuRef, onPowerAction, onClose }: PowerMenuProps) {
  return (
    <DropdownMenuContent menuRef={menuRef} className="stream-controls fixed min-w-[180px]">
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
