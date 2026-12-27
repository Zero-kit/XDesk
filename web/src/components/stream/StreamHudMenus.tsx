import { desktopHostOs } from "./streamHost";
import { tr } from "../../i18n/index.ts";
import { type RefObject, useState } from "react";
import { ExternalLink } from "lucide-react";
import { DropdownMenuAction, DropdownMenuContent, DropdownMenuItem, DropdownMenuSeparator } from "../ui";

import { displayLabel, displayModeKey, extensionModeChoices, type DisplayMode, type RemoteDisplay } from "../../lib/displayWindows";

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
  switch (desktopHostOs(deviceOs)) {
    case "macOS": return MAC_SHORTCUT_ITEMS;
    case "Linux": return LINUX_SHORTCUT_ITEMS;
    case "Windows": return WIN_SHORTCUT_ITEMS;
    default: return [];
  }
}

interface ShortcutsMenuProps {
  anchor: RefObject<HTMLButtonElement>;
  deviceOs?: string;
  canSendCAD?: boolean;
  onSendShortcut: (combo: string) => void;
  onClose: () => void;
}

export function ShortcutsMenu({ anchor, deviceOs, canSendCAD, onSendShortcut, onClose }: ShortcutsMenuProps) {
  const items = shortcutsForOS(deviceOs).filter(item => item.combo !== "Ctrl+Alt+Del" || canSendCAD);
  if (!items.length) return null;
  return (
    <DropdownMenuContent anchor={anchor} onClose={onClose} className="min-w-[190px]">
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
  anchor: RefObject<HTMLButtonElement>;
  displays: RemoteDisplay[];
  activeDisplayId: number | null;
  contextDisplayId?: number | null;
  busy?: string;
  onSelectDisplay: (id: number) => void;
  onOpenDisplayWindow?: (displayId: number) => void;
  onCreateDisplay?: (mode?: DisplayMode) => void;
  hiddenDisplayIds?: ReadonlySet<number>;
  canStopViewing?: boolean;
  onStopViewing?: (id: number) => void;
  onRemoveDisplay?: (id: number) => void;
  onDisplayMode?: (id: number, width: number, height: number, hz: number) => void;
  onClose: () => void;
}

export function DisplaysMenu({
  anchor,
  displays,
  activeDisplayId,
  contextDisplayId,
  busy,
  onSelectDisplay,
  onOpenDisplayWindow,
  onDisplayMode,
  onCreateDisplay,
  hiddenDisplayIds,
  canStopViewing,
  onStopViewing,
  onRemoveDisplay,
  onClose,
}: DisplaysMenuProps) {
  const target = displays.find(d => d.id === (contextDisplayId ?? activeDisplayId));
  const managed = target?.managed ? target : undefined;
  const context = contextDisplayId != null;
  const available = managed?.modes ?? [];
  const creation = extensionModeChoices(displays, activeDisplayId);
  return (
    <DropdownMenuContent anchor={anchor} onClose={onClose} className="min-w-[220px] max-w-[calc(100vw-16px)] max-h-[min(75vh,var(--radix-dropdown-menu-content-available-height))]">
      {busy && <div className="px-2 py-1 text-xs text-light-muted-text dark:text-dark-muted-text" role="status">{busy}</div>}
      {!busy && onCreateDisplay && (
        <>
          <div className="px-2 pt-1 text-xs font-semibold">{tr("addWirelessDisplay")}</div>
          <DisplayModePicker key="create" modes={creation.supported} presets={creation.presets} allowDefault
            onApply={mode => { onCreateDisplay(mode); onClose(); }} />
        </>
      )}
      {context && target && <div className="px-2 py-1 text-xs font-semibold">{displayLabel(target)}</div>}
      {context && target && onOpenDisplayWindow && displays.length > 1 && <DropdownMenuItem onClick={() => {
        onOpenDisplayWindow(target.id); onClose();
      }}>{tr("openDisplayHint")}</DropdownMenuItem>}
      {!onCreateDisplay && target && canStopViewing && onStopViewing && <DropdownMenuItem onClick={() => {
        onStopViewing(target.id); onClose();
      }}>{tr(context ? "stopViewingThisDisplay" : "stopViewingDisplay")}</DropdownMenuItem>}
      {!busy && !onCreateDisplay && managed && <>
        <div className="px-2 py-1 text-xs font-semibold">{tr("wirelessDisplayMode")}</div>
        <div className="px-2 font-mono text-[11px] tabular-nums text-light-muted-text dark:text-dark-muted-text">{managed.width}×{managed.height} @ {managed.refresh_rate} Hz</div>
        {onDisplayMode && available.length > 0 && <DisplayModePicker key={managed.id} modes={available}
          current={managed} onApply={mode => {
            if (mode) onDisplayMode(managed.id, mode.width, mode.height, mode.refresh_rate);
            onClose();
          }} />}
        {onRemoveDisplay && managed.is_virtual && managed.removable && displays.length > 1 && <>
          <DropdownMenuSeparator />
          <DropdownMenuItem danger onClick={() => {
            onRemoveDisplay(managed.id); onClose();
          }}>{tr("displayRemoveConfirm")}</DropdownMenuItem>
        </>}
      </>}
      {!onCreateDisplay && !context && <DropdownMenuSeparator />}
      {!onCreateDisplay && !context && displays.map((d) => {
        const isActive = d.id === activeDisplayId;
        return (
          <div key={d.id} className="flex items-center rounded-sm hover:bg-light-surface-subtle dark:hover:bg-dark-surface-subtle transition-colors">
            <DropdownMenuAction asChild>
              <button
                type="button"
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
                    {hiddenDisplayIds?.has(d.id) && !isActive ? `${tr("resumeViewingDisplay")} · ` : ""}{displayLabel(d)}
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
            </DropdownMenuAction>
            {onOpenDisplayWindow && displays.length > 1 && (
              <DropdownMenuAction asChild>
                <button
                  type="button"
                  data-tip={tr("openDisplayHint")} aria-label={tr("openDisplayHint")}
                  onClick={() => {
                    onOpenDisplayWindow(d.id);
                    onClose();
                  }}
                  className="p-1.5 mr-0.5 rounded-sm hover:bg-light-surface-subtle dark:hover:bg-dark-surface-subtle text-light-muted-text dark:text-dark-muted-text hover:text-light-on-surface dark:hover:text-dark-on-surface"
                >
                  <ExternalLink className="size-3.5" aria-hidden />
                </button>
              </DropdownMenuAction>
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
  anchor: RefObject<HTMLButtonElement>;
  onPowerAction: (action: "lock" | "sleep" | "restart" | "shutdown") => void;
  onClose: () => void;
}

export function PowerMenu({ anchor, onPowerAction, onClose }: PowerMenuProps) {
  return (
    <DropdownMenuContent anchor={anchor} onClose={onClose} className="min-w-[180px]">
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


const modeValue = displayModeKey;

function DisplayModePicker({ modes, presets, current, allowDefault, onApply }: {
  modes: DisplayMode[];
  presets?: readonly DisplayMode[];
  current?: DisplayMode;
  allowDefault?: boolean;
  onApply: (mode?: DisplayMode) => void;
}) {
  const [showMore, setShowMore] = useState(false);
  const presetValues = new Set(presets?.map(modeValue));
  const additional = presets ? modes.filter(mode => !presetValues.has(modeValue(mode))) : modes;
  const currentValue = current && modeValue(current);
  const options = (choices: readonly DisplayMode[]) => choices.map(mode => (
    <DropdownMenuItem key={modeValue(mode)} checked={current ? currentValue === modeValue(mode) : undefined}
      onClick={() => onApply(mode)}>
      <span className="font-mono text-[11px] tabular-nums">{modeValue(mode)}</span>
    </DropdownMenuItem>
  ));
  return <div className="p-1">
    {allowDefault && <DropdownMenuItem onClick={() => onApply()}>{tr("useHostDisplayDefaults")}</DropdownMenuItem>}
    {presets ? <>
      {options(presets)}
      {additional.length > 0 && <>
        <DropdownMenuSeparator />
        <DropdownMenuAction asChild onSelect={event => event.preventDefault()}>
          <button type="button" aria-expanded={showMore} onClick={() => setShowMore(!showMore)}
            className="w-full rounded-sm px-2 py-1.5 text-left text-xs hover:bg-light-surface-subtle dark:hover:bg-dark-surface-subtle">
            {tr("moreDisplayResolutions")} <span aria-hidden="true">{showMore ? "▴" : "▾"}</span>
          </button>
        </DropdownMenuAction>
        {showMore && options(additional)}
      </>}
    </> : options(modes)}
  </div>;
}
