import { useEffect, useState } from "react";
import { Laptop, Search, X } from "lucide-react";
import { Device } from "../lib/api";
import { ClientMode } from "../lib/platform";

interface CommandPaletteProps {
  open: boolean;
  onClose: () => void;
  devices: Device[];
  mode: ClientMode;
  localDeviceId?: string;
  onConnectDevice: (device: Device) => void;
}

export function CommandPalette({
  open,
  onClose,
  devices,
  mode,
  localDeviceId = "",
  onConnectDevice,
}: CommandPaletteProps) {
  const [query, setQuery] = useState("");
  const [selectedIdx, setSelectedIdx] = useState(0);

  useEffect(() => {
    setSelectedIdx(0);
  }, [open, query]);

  if (!open) return null;

  const q = query.trim().toLowerCase();
  const filteredDevices = devices.filter(
    (d) =>
      d.name.toLowerCase().includes(q) ||
      d.gpu.toLowerCase().includes(q) ||
      d.os.toLowerCase().includes(q),
  );

  return (
    <div
      className="fixed inset-0 z-50 bg-black/40 backdrop-blur-sm flex items-start justify-center pt-24 p-4 animate-backdrop-enter"
      onClick={onClose}
    >
      <div
        className="w-full max-w-lg bg-light-surface dark:bg-dark-surface border border-light-border dark:border-dark-border rounded-xl shadow-2xl overflow-hidden animate-modal-enter"
        onClick={(e) => e.stopPropagation()}
      >
        <div className="flex items-center gap-2.5 px-4 py-3 border-b border-light-border dark:border-dark-border">
          <Search className="w-4 h-4 text-light-muted-text dark:text-dark-muted-text shrink-0" />
          <input
            autoFocus
            value={query}
            onChange={(e) => setQuery(e.target.value)}
            onKeyDown={(e) => {
              if (filteredDevices.length === 0) return;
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
                  onClose();
                  onConnectDevice(target);
                }
              }
            }}
            placeholder="输入设备名、系统或显卡型号快速连接..."
            className="flex-1 bg-transparent text-[14px] focus:outline-none focus-visible:!shadow-none text-light-on-surface dark:text-dark-on-surface placeholder:text-light-muted-text"
          />
          <button
            type="button"
            onClick={onClose}
            className="p-1 rounded hover:bg-light-surface-subtle dark:hover:bg-dark-surface-subtle text-light-muted-text"
          >
            <X className="w-4 h-4" />
          </button>
        </div>

        <div className="max-h-72 overflow-y-auto p-2 divide-y divide-light-border/50 dark:divide-dark-border/50">
          {filteredDevices.length === 0 ? (
            <div className="py-8 text-center text-[13px] text-light-muted-text dark:text-dark-muted-text">
              未找到匹配设备
            </div>
          ) : (
            filteredDevices.map((d, idx) => {
              const isSelfBlocked =
                mode === "desktop" && Boolean(localDeviceId) && d.id === localDeviceId;
              const isSelected = idx === selectedIdx;
              return (
                <button
                  key={d.id}
                  type="button"
                  disabled={!d.online || !d.allow_remote_control || isSelfBlocked}
                  onMouseEnter={() => setSelectedIdx(idx)}
                  onClick={() => {
                    onClose();
                    onConnectDevice(d);
                  }}
                  className={`w-full px-3 py-2.5 rounded flex items-center justify-between gap-3 text-left transition-colors disabled:opacity-50 ${
                    isSelected
                      ? "bg-light-surface-subtle dark:bg-dark-surface-subtle"
                      : "hover:bg-light-surface-subtle dark:hover:bg-dark-surface-subtle"
                  }`}
                >
                  <div className="flex items-center gap-2.5 min-w-0">
                    <Laptop className="w-4 h-4 shrink-0 text-light-muted-text dark:text-dark-muted-text" />
                    <div className="min-w-0">
                      <div className="text-[13px] font-medium truncate" title={d.name}>
                        {d.name}
                        {isSelfBlocked ? " (本机)" : ""}
                      </div>
                      <div
                        className="text-[12px] text-light-muted-text dark:text-dark-muted-text break-words leading-snug"
                        title={[d.os, d.gpu].filter(Boolean).join(" · ")}
                      >
                        {[d.os, d.gpu].filter(Boolean).join(" · ")}
                      </div>
                    </div>
                  </div>
                  <span className="font-mono text-[12px] shrink-0 text-light-muted-text dark:text-dark-muted-text">
                    {isSelfBlocked
                      ? "本机"
                      : !d.online
                        ? "离线"
                        : !d.allow_remote_control
                          ? "禁止被控"
                          : "连接 →"}
                  </span>
                </button>
              );
            })
          )}
        </div>
      </div>
    </div>
  );
}
