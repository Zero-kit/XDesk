import * as Dialog from "@radix-ui/react-dialog";
import type { QuickTool } from "../lib/toolWindow";
import { formatOsName, isMobileOs } from "../lib/deviceOs";
import { remoteTools } from "../lib/remoteTools";
import { deviceSearchText } from "./devices/deviceSearch";
import { Button } from "./ui";
import { DeviceOsIcon } from "./devices/DeviceOsIcon";
import { tr } from "../i18n/index.ts";
import { useEffect, useId, useMemo, useRef, useState } from "react";
import { Search, X } from "lucide-react";
import { Device } from "../lib/api";
import { isApplePlatform, ClientMode } from "../lib/platform";

interface CommandPaletteProps {
  open: boolean;
  onClose: () => void;
  devices: Device[];
  mode: ClientMode;
  localDeviceId?: string;
  onOpenTool: (device: Device, tool: QuickTool) => void;
  onConnectDevice: (device: Device, viewOnly?: boolean) => void;
}

export function CommandPalette({
  open,
  onClose,
  devices,
  mode,
  localDeviceId = "",
  onOpenTool,
  onConnectDevice,
}: CommandPaletteProps) {
  const [query, setQuery] = useState("");
  const [selectedId, setSelectedId] = useState<string | null>(null);
  const listId = useId();
  const searchInput = useRef<HTMLInputElement>(null);
  const previousFocus = useRef<HTMLElement | null>(null);

  useEffect(() => {
    if (!open) {
      setQuery("");
      setSelectedId(null);
    }
  }, [open]);

  const results = useMemo(() => open ? devices.map(device => {
    const self = mode === "desktop" && device.id === localDeviceId;
    return { device, self, text: deviceSearchText(device), blocked: self || !device.online || !device.allow_remote_control };
  }) : [], [devices, mode, localDeviceId, open]);
  const term = query.trim().toLowerCase();
  const filtered = useMemo(() => term ? results.filter(row => row.text.includes(term)) : results, [results, term]);
  const options = useMemo(() => filtered.filter(row => !row.blocked), [filtered]);
  const index = Math.max(0, options.findIndex(row => row.device.id === selectedId));
  const selected = options[index]?.device;
  const mobileSelection = selected && isMobileOs(selected.os);
  const tools = remoteTools(selected);
  const optionId = (id: string) => listId + "-" + encodeURIComponent(id);
  const activeId = selected && optionId(selected.id);

  useEffect(() => {
    if (activeId) document.getElementById(activeId)?.scrollIntoView({ block: "nearest" });
  }, [activeId, term, filtered]);

  if (!open) return null;

  const connect = (device: Device) => {
    onClose();
    onConnectDevice(device, isMobileOs(device.os));
  };

  return (
    <Dialog.Root open={open} onOpenChange={(next) => { if (!next) onClose(); }}>
      <Dialog.Portal>
        <Dialog.Overlay className="fixed inset-0 z-50 bg-black/40 backdrop-blur-sm animate-backdrop-enter" />
        <Dialog.Content
          aria-describedby={undefined}
          onOpenAutoFocus={(event) => {
            const focused = document.activeElement;
            previousFocus.current = focused instanceof HTMLElement ? focused : null;
            if (!searchInput.current) return;
            event.preventDefault();
            searchInput.current.focus();
          }}
          onCloseAutoFocus={(event) => {
            const focused = previousFocus.current;
            if (!focused?.isConnected) return;
            event.preventDefault();
            focused.focus();
          }}
          onEscapeKeyDown={(event) => { if (event.isComposing || event.keyCode === 229) event.preventDefault(); }}
          className="fixed left-1/2 top-[min(6rem,10vh)] z-50 flex max-h-[calc(100dvh-min(6rem,10vh)-1rem)] w-[calc(100%-2rem)] max-w-lg [translate:-50%_0] flex-col overflow-hidden rounded-xl border border-border bg-card text-card-foreground shadow-2xl animate-modal-enter"
        >
          <Dialog.Title className="sr-only">{tr("searchDevices")}</Dialog.Title>
          <div className="flex items-center gap-2.5 px-4 py-3 border-b border-border">
            <Search className="w-4 h-4 text-muted-foreground shrink-0" />
            <input
              ref={searchInput}
              role="combobox"
              aria-label={tr("searchDevices")}
              aria-controls={listId}
              aria-expanded
              aria-autocomplete="list"
              aria-activedescendant={activeId}
              value={query}
              onChange={event => { setSelectedId(null); setQuery(event.target.value); }}
              onKeyDown={(e) => {
                if (e.defaultPrevented || e.nativeEvent.isComposing || e.keyCode === 229 || !selected ||
                    e.metaKey || e.ctrlKey || (e.shiftKey && e.altKey)) return;
                if (!e.shiftKey && !e.altKey && (e.key === "ArrowDown" || e.key === "ArrowUp")) {
                  e.preventDefault();
                  const step = e.key === "ArrowDown" ? 1 : -1;
                  setSelectedId(options[(index + step + options.length) % options.length].device.id);
                } else if (e.key === "Enter" && !e.repeat) {
                  e.preventDefault();
                  const tool = e.shiftKey ? "files" : e.altKey ? "terminal" : null;
                  if (tool) {
                    if (!tools[tool]) return;
                    onClose();
                    onOpenTool(selected, tool);
                  } else connect(selected);
                }
              }}
              placeholder={tr("deviceSearchHint")}
              className="min-w-0 flex-1 bg-transparent text-[14px] focus:outline-none focus-visible:!shadow-none text-card-foreground placeholder:text-muted-foreground"
            />
            <Button
              variant="ghost" size="sm"
              onClick={onClose}
              aria-label={tr("close")} data-tip={tr("close")} data-tip-kbd="Esc"
              className="size-8 p-0"
            >
              <X className="w-4 h-4" />
            </Button>
          </div>

          <div id={listId} role="listbox" aria-label={tr("searchDevices")} className="min-h-0 max-h-72 overflow-y-auto p-2 space-y-0.5">
            {filtered.length === 0 ? (
              <div className="py-8 text-center text-[13px] text-muted-foreground">
                {tr("noMatchingDevices")}
              </div>
            ) : (
              filtered.map(({ device: d, self: isSelfBlocked, blocked }) => {
                const isSelected = d.id === selected?.id;
                const mobile = isMobileOs(d.os);
                return (
                  <button
                    key={d.id}
                    data-palette-selected={isSelected}
                    id={optionId(d.id)}
                    type="button"
                    role="option"
                    aria-selected={isSelected}
                    tabIndex={-1}
                    disabled={blocked}
                    onPointerMove={event => {
                      if (!blocked && !isSelected && event.pointerType === "mouse") setSelectedId(d.id);
                    }}
                    onClick={() => connect(d)}
                    className={`w-full px-3 py-2.5 rounded-md flex items-center justify-between gap-3 text-left transition-colors disabled:opacity-50 ${
                      isSelected
                        ? "bg-muted "
                        : "hover:bg-muted "
                    }`}
                  >
                    <div className="flex flex-1 items-center gap-2.5 min-w-0">
                      <DeviceOsIcon os={d.os} className="w-4 h-4 shrink-0 text-muted-foreground" />
                      <div className="min-w-0">
                        <div className="text-[13px] font-medium truncate" data-tip={d.name} data-tip-truncate>
                          {d.name}
                          {isSelfBlocked ? tr("thisDeviceSuffix") : ""}
                        </div>
                        <div
                          className="text-[12px] text-muted-foreground [overflow-wrap:anywhere] leading-snug"
                        >
                          {[d.group_name, formatOsName(d.os), d.gpu, d.notes].filter(Boolean).join(" · ")}
                        </div>
                      </div>
                    </div>
                    <span className="max-w-[45%] shrink-0 text-right text-xs text-muted-foreground [overflow-wrap:anywhere]">
                      {isSelfBlocked ? tr("thisDevice") : mobile && d.controller_online && blocked ? tr("mobileClientOnly")
                        : !d.online ? tr("offline") : !d.allow_remote_control ? tr("remoteAccessDisabled") : tr(mobile ? "watchScreen" : "connect")}
                    </span>
                  </button>
                );
              })
            )}
          </div>
          <div className="flex flex-wrap gap-x-3 gap-y-1 border-t border-border px-4 py-2 text-xs text-muted-foreground">
            {[
              ...(selected ? [["↵", tr(mobileSelection ? "watchScreen" : "connect")]] : []),
              ...(tools.files ? [["⇧ ↵", tr("files")]] : []),
              ...(tools.terminal ? [[isApplePlatform() ? "⌥ ↵" : "Alt ↵", tr("terminal")]] : []),
              ["Esc", tr("close")],
            ].map(([shortcut, label]) => (
              <span key={shortcut} className="inline-flex items-center gap-1.5">
                <kbd className="rounded-sm border border-border bg-muted px-1.5 py-0.5 font-mono text-[11px]">{shortcut}</kbd>
                {label}
              </span>
            ))}
          </div>
        </Dialog.Content>
      </Dialog.Portal>
    </Dialog.Root>
  );
}
