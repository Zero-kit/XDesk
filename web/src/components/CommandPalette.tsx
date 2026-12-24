import * as Dialog from "@radix-ui/react-dialog";
import type { QuickTool } from "../lib/toolWindow";
import { formatOsName } from "../lib/deviceOs";
import { DeviceOsIcon } from "./devices/DeviceOsIcon";
import { tr } from "../i18n/index.ts";
import { useEffect, useRef, useState } from "react";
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
  onConnectDevice: (device: Device) => void;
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
  const [selectedIdx, setSelectedIdx] = useState(0);
  const searchInput = useRef<HTMLInputElement>(null);
  const previousFocus = useRef<HTMLElement | null>(null);

  useEffect(() => {
    if (!open) setQuery("");
    setSelectedIdx(0);
  }, [open, query]);

  useEffect(() => {
    if (open) document.querySelector("[data-palette-selected=true]")?.scrollIntoView({ block: "nearest" });
  }, [open, selectedIdx]);

  if (!open) return null;

  const q = query.trim().toLowerCase();
  const filteredDevices = devices.filter(
    (d) =>
      (d.group_name || "").toLowerCase().includes(q) ||
      (d.notes || "").toLowerCase().includes(q) ||
      d.name.toLowerCase().includes(q) ||
      d.gpu?.toLowerCase().includes(q) ||
      formatOsName(d.os).toLowerCase().includes(q) ||
      d.os?.toLowerCase().includes(q),
  );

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
          onEscapeKeyDown={(event) => { if (event.isComposing) event.preventDefault(); }}
          className="fixed left-1/2 top-[min(6rem,10vh)] z-50 flex max-h-[calc(100dvh-min(6rem,10vh)-1rem)] w-[calc(100%-2rem)] max-w-lg [translate:-50%_0] flex-col overflow-hidden rounded-xl border border-light-border bg-light-surface text-light-on-surface shadow-2xl animate-modal-enter dark:border-dark-border dark:bg-dark-surface dark:text-dark-on-surface"
        >
          <Dialog.Title className="sr-only">{tr("searchDevices")}</Dialog.Title>
          <div className="flex items-center gap-2.5 px-4 py-3 border-b border-light-border dark:border-dark-border">
            <Search className="w-4 h-4 text-light-muted-text dark:text-dark-muted-text shrink-0" />
            <input
              ref={searchInput}
              value={query}
              onChange={(e) => setQuery(e.target.value)}
              onKeyDown={(e) => {
                if (e.nativeEvent.isComposing || filteredDevices.length === 0) return;
                if (e.key === "ArrowDown") {
                  e.preventDefault();
                  setSelectedIdx((i) => (i + 1) % filteredDevices.length);
                } else if (e.key === "ArrowUp") {
                  e.preventDefault();
                  setSelectedIdx((i) => (i - 1 + filteredDevices.length) % filteredDevices.length);
                } else if (e.key === "Enter") {
                  e.preventDefault();
                  const target = filteredDevices[selectedIdx] ?? filteredDevices[0];
                  if (!target) return;
                  const blocked =
                    !target.online ||
                    !target.allow_remote_control ||
                    (mode === "desktop" && Boolean(localDeviceId) && target.id === localDeviceId);
                  if (!blocked) {
                    const tool = e.shiftKey ? "files" : e.altKey ? "terminal" : null;
                    if (tool && /android|ios|ipad|iphone/i.test(target.os)) return;
                    onClose();
                    if (tool) onOpenTool(target, tool);
                    else onConnectDevice(target);
                  }
                }
              }}
              placeholder={tr("deviceSearchHint")}
              className="min-w-0 flex-1 bg-transparent text-[14px] focus:outline-none focus-visible:!shadow-none text-light-on-surface dark:text-dark-on-surface placeholder:text-light-muted-text"
            />
            <button
              type="button"
              onClick={onClose}
              aria-label={tr("close")} data-tip={tr("close")} data-tip-kbd="Esc"
              className="p-1 rounded-md hover:bg-light-surface-subtle dark:hover:bg-dark-surface-subtle text-light-muted-text"
            >
              <X className="w-4 h-4" />
            </button>
          </div>

          <div className="min-h-0 max-h-72 overflow-y-auto p-2 space-y-0.5">
            {filteredDevices.length === 0 ? (
              <div className="py-8 text-center text-[13px] text-light-muted-text dark:text-dark-muted-text">
                {tr("noMatchingDevices")}
              </div>
            ) : (
              filteredDevices.map((d, idx) => {
                const isSelfBlocked = mode === "desktop" && Boolean(localDeviceId) && d.id === localDeviceId;
                const isSelected = idx === selectedIdx;
                return (
                  <button
                    key={d.id}
                    data-palette-selected={isSelected}
                    type="button"
                    disabled={!d.online || !d.allow_remote_control || isSelfBlocked}
                    onMouseEnter={() => setSelectedIdx(idx)}
                    onClick={() => {
                      onClose();
                      onConnectDevice(d);
                    }}
                    className={`w-full px-3 py-2.5 rounded-md flex items-center justify-between gap-3 text-left transition-colors disabled:opacity-50 ${
                      isSelected
                        ? "bg-light-surface-subtle dark:bg-dark-surface-subtle"
                        : "hover:bg-light-surface-subtle dark:hover:bg-dark-surface-subtle"
                    }`}
                  >
                    <div className="flex items-center gap-2.5 min-w-0">
                      <DeviceOsIcon os={d.os} className="w-4 h-4 shrink-0 text-light-muted-text dark:text-dark-muted-text" />
                      <div className="min-w-0">
                        <div className="text-[13px] font-medium truncate" data-tip={d.name} data-tip-truncate>
                          {d.name}
                          {isSelfBlocked ? tr("thisDeviceSuffix") : ""}
                        </div>
                        <div
                          className="text-[12px] text-light-muted-text dark:text-dark-muted-text break-words leading-snug"
                        >
                          {[d.group_name, formatOsName(d.os), d.gpu, d.notes].filter(Boolean).join(" · ")}
                        </div>
                      </div>
                    </div>
                    <span className="font-mono text-[12px] shrink-0 text-light-muted-text dark:text-dark-muted-text">
                      {isSelfBlocked ? tr("thisDevice") : !d.online ? tr("offline") : !d.allow_remote_control ? tr("remoteAccessDisabled") : tr("connect")}
                    </span>
                  </button>
                );
              })
            )}
          </div>
          <div className="flex flex-wrap gap-x-3 gap-y-1 border-t border-light-border dark:border-dark-border px-4 py-2 text-xs text-light-muted-text dark:text-dark-muted-text">
            {[
              ["↵", tr("connect")],
              ["⇧ ↵", tr("files")],
              [isApplePlatform() ? "⌥ ↵" : "Alt ↵", tr("terminal")],
              ["Esc", tr("close")],
            ].map(([shortcut, label]) => (
              <span key={shortcut} className="inline-flex items-center gap-1.5">
                <kbd className="rounded-sm border border-light-border bg-light-surface-subtle px-1.5 py-0.5 font-mono text-[11px] dark:border-dark-border dark:bg-dark-surface-subtle">{shortcut}</kbd>
                {label}
              </span>
            ))}
          </div>
        </Dialog.Content>
      </Dialog.Portal>
    </Dialog.Root>
  );
}
