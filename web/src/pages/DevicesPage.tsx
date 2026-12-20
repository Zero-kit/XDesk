import { useEffect, useMemo, useState } from "react";
import { Download, Monitor } from "lucide-react";
import { deleteDevice, Device, sendDeviceCommand, updateDevice, wakeDevice } from "../lib/api";
import { ClientMode } from "../lib/platform";
import { compareSemver } from "../lib/updater";
import { Button } from "../components/ui";
import { useDevicePreviews } from "../hooks/useDevicePreviews";
import { DeviceCard } from "../components/devices/DeviceCard";

interface DevicesPageProps {
  mode: ClientMode;
  devices: Device[];
  localDeviceId: string;
  serverVersion?: string;
  onRefresh: () => Promise<void>;
  onConnect: (device: Device) => void;
}

export function DevicesPage({
  mode,
  devices,
  localDeviceId,
  serverVersion,
  onRefresh,
  onConnect,
}: DevicesPageProps) {
  const [menuOpenId, setMenuOpenId] = useState<string | null>(null);
  const [confirmDeleteId, setConfirmDeleteId] = useState<string | null>(null);
  const [confirmCmd, setConfirmCmd] = useState<{ id: string; action: "reboot" | "shutdown" } | null>(null);
  const [commandStatus, setCommandStatus] = useState<Record<string, string>>({});
  const [renamingId, setRenamingId] = useState<string | null>(null);
  const [renameText, setRenameText] = useState("");
  const [wakingId, setWakingId] = useState<string | null>(null);
  const [wakeStatus, setWakeStatus] = useState<Record<string, string>>({});
  const [activeGroup, setActiveGroup] = useState<string>("ALL");
  const [editingMetaId, setEditingMetaId] = useState<string | null>(null);
  const [metaGroup, setMetaGroup] = useState("");
  const [metaNotes, setMetaNotes] = useState("");

  const groups = useMemo(() => {
    const set = new Set<string>();
    for (const d of devices) {
      if (d.group_name?.trim()) set.add(d.group_name.trim());
    }
    return Array.from(set).sort();
  }, [devices]);

  const sortedDevices = useMemo(() => {
    const filtered = activeGroup === "ALL" ? devices : devices.filter((d) => (d.group_name || "") === activeGroup);
    return [...filtered].sort((a, b) => {
      if (localDeviceId) {
        if (a.id === localDeviceId && b.id !== localDeviceId) return -1;
        if (b.id === localDeviceId && a.id !== localDeviceId) return 1;
      }
      if (a.online !== b.online) {
        return a.online ? -1 : 1;
      }
      return a.id.localeCompare(b.id);
    });
  }, [devices, localDeviceId, activeGroup]);

  const { previews, refreshingPreviewId, loadPreview, registerCardEl } = useDevicePreviews(
    sortedDevices,
    mode,
    localDeviceId,
  );

  useEffect(() => {
    if (!menuOpenId) return;
    const onMouseDown = (e: MouseEvent) => {
      if (!(e.target instanceof Element) || !e.target.closest(`[data-device-menu="${menuOpenId}"]`)) {
        setMenuOpenId(null);
        setConfirmDeleteId(null);
        setConfirmCmd(null);
      }
    };
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === "Escape") {
        setMenuOpenId(null);
        setConfirmDeleteId(null);
        setConfirmCmd(null);
      }
    };
    document.addEventListener("mousedown", onMouseDown);
    document.addEventListener("keydown", onKeyDown);
    return () => {
      document.removeEventListener("mousedown", onMouseDown);
      document.removeEventListener("keydown", onKeyDown);
    };
  }, [menuOpenId]);

  const handleRenameSubmit = async (id: string) => {
    if (!renameText.trim()) {
      setRenamingId(null);
      return;
    }
    try {
      await updateDevice(id, { name: renameText.trim() });
      setRenamingId(null);
      await onRefresh();
    } catch {
      setRenamingId(null);
    }
  };

  const handleMetaSubmit = async (id: string) => {
    try {
      await updateDevice(id, { group_name: metaGroup.trim(), notes: metaNotes.trim() });
      setEditingMetaId(null);
      await onRefresh();
    } catch {
      setEditingMetaId(null);
    }
  };

  const handleDelete = async (id: string) => {
    setMenuOpenId(null);
    setConfirmDeleteId(null);
    setConfirmCmd(null);
    try {
      await deleteDevice(id);
      await onRefresh();
    } catch {
      // ignore
    }
  };

  const handleSendCommand = async (id: string, action: "update" | "reboot" | "shutdown") => {
    setMenuOpenId(null);
    setConfirmDeleteId(null);
    setConfirmCmd(null);
    const labelMap = {
      update: "已下发远程更新指令",
      reboot: "已下发重启指令",
      shutdown: "已下发关机指令",
    };
    try {
      await sendDeviceCommand(id, action);
      setCommandStatus((prev) => ({ ...prev, [id]: labelMap[action] }));
    } catch (err) {
      const msg = err instanceof Error ? err.message : "指令发送失败";
      setCommandStatus((prev) => ({ ...prev, [id]: msg === "device_offline" ? "设备已离线" : "指令下发失败" }));
    } finally {
      window.setTimeout(() => {
        setCommandStatus((prev) => {
          const next = { ...prev };
          delete next[id];
          return next;
        });
      }, 4000);
    }
  };

  const handleWake = async (id: string) => {
    if (wakingId === id) return;
    setWakingId(id);
    try {
      await wakeDevice(id);
      setWakeStatus((prev) => ({ ...prev, [id]: "已发送唤醒包" }));
    } catch (err) {
      const msg = err instanceof Error ? err.message : "唤醒失败";
      const label =
        msg === "no_online_relay_host"
          ? "需有同账号在线设备代发"
          : msg === "device_mac_unavailable"
            ? "设备未上报 MAC"
            : "唤醒失败";
      setWakeStatus((prev) => ({ ...prev, [id]: label }));
    } finally {
      setWakingId(null);
      window.setTimeout(() => {
        setWakeStatus((prev) => {
          const next = { ...prev };
          delete next[id];
          return next;
        });
      }, 3500);
    }
  };

  const onlineCount = useMemo(() => devices.filter((d) => d.online).length, [devices]);
  const outdatedOnlineDesktops = useMemo(() => {
    if (!serverVersion) return [];
    return devices.filter(
      (d) =>
        d.online &&
        d.allow_remote_control &&
        d.id !== localDeviceId &&
        !/android|ios|iphone|ipad/i.test(d.os) &&
        Boolean(d.version) &&
        compareSemver(serverVersion, d.version!) > 0,
    );
  }, [devices, serverVersion, localDeviceId]);

  const [batchUpdating, setBatchUpdating] = useState(false);
  const handleBatchUpdate = async () => {
    if (batchUpdating || outdatedOnlineDesktops.length === 0) return;
    setBatchUpdating(true);
    try {
      await Promise.allSettled(
        outdatedOnlineDesktops.map((d) => handleSendCommand(d.id, "update")),
      );
    } finally {
      setBatchUpdating(false);
    }
  };

  return (
    <div className="flex flex-col gap-5">
      {devices.length > 0 && (
        <div className="flex flex-wrap items-center justify-between gap-2 text-[12px] text-light-muted-text dark:text-dark-muted-text">
          <div className="flex flex-wrap items-center gap-2">
            <span>
              共{" "}
              <span className="font-mono font-medium text-light-on-surface dark:text-dark-on-surface">
                {devices.length}
              </span>{" "}
              台设备 · <span className="font-mono font-medium text-online">{onlineCount}</span> 台在线
            </span>
            {groups.length > 0 && (
              <div className="flex flex-wrap items-center gap-1 ml-2">
                <button
                  type="button"
                  onClick={() => setActiveGroup("ALL")}
                  className={`px-2 py-0.5 rounded-full text-[11px] border ${
                    activeGroup === "ALL"
                      ? "bg-light-on-surface dark:bg-dark-on-surface text-light-surface dark:text-dark-surface border-transparent"
                      : "border-light-border dark:border-dark-border hover:bg-light-surface-subtle dark:hover:bg-dark-surface-subtle"
                  }`}
                >
                  全部
                </button>
                {groups.map((g) => (
                  <button
                    key={g}
                    type="button"
                    onClick={() => setActiveGroup(g)}
                    className={`px-2 py-0.5 rounded-full text-[11px] border ${
                      activeGroup === g
                        ? "bg-light-on-surface dark:bg-dark-on-surface text-light-surface dark:text-dark-surface border-transparent"
                        : "border-light-border dark:border-dark-border hover:bg-light-surface-subtle dark:hover:bg-dark-surface-subtle"
                    }`}
                  >
                    {g}
                  </button>
                ))}
              </div>
            )}
          </div>
          {outdatedOnlineDesktops.length >= 2 && (
            <Button
              variant="secondary"
              size="sm"
              disabled={batchUpdating}
              onClick={() => void handleBatchUpdate()}
            >
              <Download className="w-3.5 h-3.5" />
              <span>{batchUpdating ? "正在下发…" : `一键更新全部 (${outdatedOnlineDesktops.length})`}</span>
            </Button>
          )}
        </div>
      )}

      {devices.length === 0 ? (
        <div className="rounded-lg bg-light-surface dark:bg-dark-surface border border-light-border dark:border-dark-border p-12 text-center flex flex-col items-center gap-3">
          <Monitor className="w-8 h-8 text-light-muted-text dark:text-dark-muted-text" />
          <div className="text-[15px] font-semibold">暂无已注册设备</div>
          <p className="text-[13px] text-light-muted-text dark:text-dark-muted-text max-w-md">
            在需要被控的电脑上安装并登录同账号的 XDesk 桌面端，设备上线后会自动出现在这里。
          </p>
        </div>
      ) : (
        <div className="grid grid-cols-1 md:grid-cols-2 lg:grid-cols-3 gap-4 items-stretch">
          {sortedDevices.map((d, idx) => (
            <DeviceCard
              key={d.id}
              device={d}
              index={idx}
              mode={mode}
              localDeviceId={localDeviceId}
              serverVersion={serverVersion}
              onlineCount={onlineCount}
              previewUrl={d.online && d.allow_remote_control ? previews[d.id] : undefined}
              refreshingPreview={refreshingPreviewId === d.id}
              menuOpen={menuOpenId === d.id}
              confirmDelete={confirmDeleteId === d.id}
              confirmCommand={confirmCmd?.id === d.id ? confirmCmd.action : null}
              commandStatus={commandStatus[d.id]}
              renaming={renamingId === d.id}
              renameText={renameText}
              editingMeta={editingMetaId === d.id}
              metaGroup={metaGroup}
              metaNotes={metaNotes}
              waking={wakingId === d.id}
              wakeStatus={wakeStatus[d.id]}
              onRegisterEl={registerCardEl}
              onConnect={onConnect}
              onRefreshPreview={(id) => void loadPreview(id, true)}
              onToggleMenu={() => {
                setConfirmDeleteId(null);
                setConfirmCmd(null);
                setMenuOpenId(menuOpenId === d.id ? null : d.id);
              }}
              onStartRename={() => {
                setMenuOpenId(null);
                setConfirmDeleteId(null);
                setConfirmCmd(null);
                setRenamingId(d.id);
                setRenameText(d.name);
              }}
              onRenameTextChange={setRenameText}
              onRenameSubmit={() => void handleRenameSubmit(d.id)}
              onStartEditMeta={() => {
                setMenuOpenId(null);
                setConfirmDeleteId(null);
                setConfirmCmd(null);
                setEditingMetaId(d.id);
                setMetaGroup(d.group_name || "");
                setMetaNotes(d.notes || "");
              }}
              onMetaGroupChange={setMetaGroup}
              onMetaNotesChange={setMetaNotes}
              onMetaCancel={() => setEditingMetaId(null)}
              onMetaSubmit={() => void handleMetaSubmit(d.id)}
              onRequestDelete={() => {
                setConfirmCmd(null);
                setConfirmDeleteId(d.id);
              }}
              onConfirmDelete={() => void handleDelete(d.id)}
              onRequestCommand={(action) => {
                setConfirmDeleteId(null);
                setConfirmCmd({ id: d.id, action });
              }}
              onSendCommand={(action) => void handleSendCommand(d.id, action)}
              onWake={() => void handleWake(d.id)}
            />
          ))}
        </div>
      )}
    </div>
  );
}
