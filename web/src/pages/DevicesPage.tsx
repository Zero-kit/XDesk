import { usePortForwardStatus } from "../hooks/usePortForwardStatus";
import { UpdatePolicyContext } from "../hooks/useUpdatePolicies";
import { devicePreferences, devicePreferencesEvent, updateDevicePreference } from "../lib/devicePreferences";
import type { HeadlessMode } from "../lib/toolWindow";
import { isMobileOs } from "../lib/deviceOs";
import { tr } from "../i18n/index.ts";
import { useContext, useEffect, useMemo, useRef, useState } from "react";
import { Download, Monitor, Search, X } from "lucide-react";
import { ApiError, deleteDevice, Device, isDeviceOnline, sendDeviceCommand, updateDevice, wakeDevice } from "../lib/api";
import { ClientMode, invokeTauri } from "../lib/platform";
import { compareSemver } from "../lib/updater";
import { Button, ConfirmDialog, Input } from "../components/ui";
import { useDevicePreviews } from "../hooks/useDevicePreviews";
import { DeviceCard } from "../components/devices/DeviceCard";

interface DevicesPageProps {
  mode: ClientMode;
  devices: Device[];
  loading?: boolean;
  loadFailed?: boolean;
  localDeviceId: string;
  serverVersion?: string;
  onRefresh: () => Promise<void>;
  onOpenHostSettings: () => void;
  onConnect: (device: Device, viewOnly?: boolean) => void;
  onOpenTool: (device: Device, tool: HeadlessMode) => void;
}

export function DevicesPage({
  mode,
  devices,
  loading = false,
  loadFailed = false,
  localDeviceId,
  serverVersion,
  onRefresh,
  onOpenHostSettings,
  onConnect,
  onOpenTool,
}: DevicesPageProps) {
  const { rules: forwarding } = usePortForwardStatus(mode === "desktop");
  const [hostSessions, setHostSessions] = useState(0);
  useEffect(() => {
    if (mode !== "desktop") return;
    let live = true;
    let timer = 0;
    const read = async () => {
      const count = await invokeTauri<number>("host_session_count");
      if (!live) return;
      if (count != null) setHostSessions(count);
      timer = window.setTimeout(read, 750);
    };
    void read();
    return () => { live = false; window.clearTimeout(timer); };
  }, [mode]);
  const forwardingCounts = useMemo(() => {
    const counts = new Map<string, number>();
    for (const rule of forwarding) {
      if (rule.listening) counts.set(rule.device_id, (counts.get(rule.device_id) ?? 0) + 1);
    }
    return counts;
  }, [forwarding]);
  const [menuOpenId, setMenuOpenId] = useState<string | null>(null);
  const [confirmDeleteId, setConfirmDeleteId] = useState<string | null>(null);
  const [confirmCmd, setConfirmCmd] = useState<{ id: string; action: "update" | "reboot" | "shutdown" } | null>(null);
  const [commandStatus, setCommandStatus] = useState<Record<string, { text: string; error?: boolean }>>({});
  const [renamingId, setRenamingId] = useState<string | null>(null);
  const [renameText, setRenameText] = useState("");
  const [wakingId, setWakingId] = useState<string | null>(null);
  const [wakeStatus, setWakeStatus] = useState<Record<string, string>>({});
  const [selectedGroup, setSelectedGroup] = useState<string | null>(null);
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

  const activeGroup = selectedGroup !== null && groups.includes(selectedGroup) ? selectedGroup : null;
  useEffect(() => {
    if (activeGroup !== selectedGroup) setSelectedGroup(null);
  }, [activeGroup, selectedGroup]);

  const [onlineOnly, setOnlineOnly] = useState(false);
  const [query, setQuery] = useState("");
  const searchInput = useRef<HTMLInputElement>(null);
  const [preferences, setPreferences] = useState(devicePreferences);
  useEffect(() => {
    const update = () => setPreferences(devicePreferences());
    window.addEventListener(devicePreferencesEvent, update);
    window.addEventListener("storage", update);
    return () => {
      window.removeEventListener(devicePreferencesEvent, update);
      window.removeEventListener("storage", update);
    };
  }, []);
  const local = mode === "desktop" ? devices.find(device => device.id === localDeviceId) : undefined;
  const hasRemoteDevices = devices.some(device => device !== local);
  const sortedDevices = useMemo(() => {
    const term = query.trim().toLocaleLowerCase();
    const filtered = devices.filter(d => d !== local &&
      (!onlineOnly || isDeviceOnline(d)) &&
      (activeGroup === null || d.group_name?.trim() === activeGroup) &&
      (!term || [d.name, d.group_name, d.notes, d.id].some(value => value?.toLocaleLowerCase().includes(term))),
    );
    return filtered.sort((a, b) =>
      Number(Boolean(preferences[b.id]?.favorite)) - Number(Boolean(preferences[a.id]?.favorite)) ||
      (preferences[b.id]?.connectedAt ?? 0) - (preferences[a.id]?.connectedAt ?? 0) ||
      Number(isDeviceOnline(b)) - Number(isDeviceOnline(a)) ||
      a.name.localeCompare(b.name) || a.id.localeCompare(b.id),
    );
  }, [devices, local, activeGroup, onlineOnly, query, preferences]);

  const deviceSections = [
    { label: "computerDevices" as const, devices: sortedDevices.filter(d => !isMobileOs(d.os)) },
    { label: "mobileDevices" as const, devices: sortedDevices.filter(d => isMobileOs(d.os)) },
  ].filter(section => section.devices.length > 0);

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

  const showDeviceStatus = (id: string, text: string, error = false) => {
    setCommandStatus((prev) => ({ ...prev, [id]: { text, error } }));
    window.setTimeout(() => {
      setCommandStatus((prev) => {
        if (prev[id]?.text !== text) return prev;
        const next = { ...prev };
        delete next[id];
        return next;
      });
    }, 4000);
  };

  const handleRenameSubmit = async (id: string) => {
    if (!renameText.trim()) {
      setRenamingId(null);
      return;
    }
    try {
      await updateDevice(id, { name: renameText.trim() });
      setRenamingId(null);
      await onRefresh();
    } catch (err) {
      setRenamingId(null);
      showDeviceStatus(id, err instanceof ApiError ? err.message : tr("commandFailed"), true);
    }
  };

  const handleMetaSubmit = async (id: string) => {
    try {
      await updateDevice(id, { group_name: metaGroup.trim(), notes: metaNotes.trim() });
      setEditingMetaId(null);
      await onRefresh();
    } catch (err) {
      setEditingMetaId(null);
      showDeviceStatus(id, err instanceof ApiError ? err.message : tr("commandFailed"), true);
    }
  };

  const handleDelete = async (id: string) => {
    setMenuOpenId(null);
    setConfirmDeleteId(null);
    setConfirmCmd(null);
    try {
      await deleteDevice(id);
      await onRefresh();
    } catch (err) {
      showDeviceStatus(id, err instanceof ApiError ? err.message : tr("commandFailed"), true);
    }
  };

  const handleSendCommand = async (id: string, action: "update" | "reboot" | "shutdown") => {
    setMenuOpenId(null);
    setConfirmDeleteId(null);
    setConfirmCmd(null);
    const labelMap = {
      update: tr("remoteUpdateRequested"),
      reboot: tr("restartRequested"),
      shutdown: tr("shutdownRequested"),
    };
    try {
      await sendDeviceCommand(id, action);
      showDeviceStatus(id, labelMap[action]);
    } catch (err) {
      const message = err instanceof ApiError ? err.message : tr("commandFailed");
      showDeviceStatus(id, message, true);
    }
  };

  const handleWake = async (id: string) => {
    if (wakingId === id) return;
    setWakingId(id);
    try {
      await wakeDevice(id);
      setWakeStatus((prev) => ({ ...prev, [id]: tr("wakePacketSent") }));
    } catch (err) {
      const label = err instanceof ApiError ? err.message : tr("wakeFailed");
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

  const remoteCount = devices.length - Number(Boolean(local));
  const onlineCount = devices.filter(device => device !== local && isDeviceOnline(device)).length;
  const onlineHostCount = useMemo(() => devices.filter(d => d.online).length, [devices]);
  const outdatedOnlineDesktops = useMemo(() => {
    if (!serverVersion) return [];
    return devices.filter(
      (d) =>
        d.online &&
        d.allow_remote_control &&
        d.id !== localDeviceId &&
        !isMobileOs(d.os) &&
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

  const target = devices.find(d=>d.id===(confirmDeleteId ?? confirmCmd?.id));
  const confirmingUpdate = confirmCmd?.action === "update";
  const policies = useContext(UpdatePolicyContext);
  const policy = policies?.loadError ? undefined : policies?.snapshot?.devices.find(device => device.device_id === target?.id);
  const reportedChannel = policy?.reported_update_channel;
  const channelPending = policy && policy.reported_update_channel_rev !== null &&
    policy.reported_update_channel_rev < policy.update_channel_rev;
  const remoteUpdateDescription = [
    tr("remoteUpdateWarning"),
    reportedChannel ? tr("deviceReportedChannel", tr(reportedChannel === "preview" ? "previewChannel" : "stableChannel"))
      : tr("remoteUpdateChannelUnknown"),
    channelPending && tr("remoteUpdateChannelPending"),
  ].filter(Boolean).join(" ");
  const action = confirmDeleteId ? tr("remove")
    : confirmingUpdate ? tr("remoteUpdate") : confirmCmd?.action === "shutdown" ? tr("shutDown") : tr("restart");
  return (
    <div className="flex flex-col gap-5">
      {local && (
        <div className="flex flex-wrap items-center gap-x-3 gap-y-2 rounded-lg border border-light-border px-3 py-2 text-xs dark:border-dark-border">
          <span className={`size-2 rounded-full ${local.online ? "bg-online" : "bg-light-muted-text"}`} aria-hidden />
          <strong className="font-medium">{tr("thisDevice")} · {local.name}</strong>
          <span className="secondary-text">{tr(hostSessions > 0 ? "hostSessionControlling" : local.online ? local.allow_remote_control ? "hostReadyForConnections" : "hostingDisabled" : "offline")}</span>
          {local.online && local.cpu_percent != null && <span className="secondary-text tabular-nums">CPU {local.cpu_percent}%</span>}
          {local.online && local.mem_percent != null && <span className="secondary-text tabular-nums">RAM {local.mem_percent}%</span>}
          {local.version && <span className="secondary-text font-mono">v{local.version}</span>}
          <Button size="xs" variant="ghost" className="ml-auto" onClick={onOpenHostSettings}>{tr("hostSettings")}</Button>
        </div>
      )}
      {hasRemoteDevices && (
        <div className="flex flex-wrap items-center justify-between gap-2 text-[12px] text-light-muted-text dark:text-dark-muted-text">
          <div className="flex flex-wrap items-center gap-2">
            <div className="relative w-44 max-w-full">
              <Search aria-hidden="true" className="pointer-events-none absolute left-2.5 top-1/2 size-3.5 -translate-y-1/2" />
              <Input ref={searchInput} value={query} onChange={event => setQuery(event.target.value)} type="search"
                aria-label={tr("searchDevices")} placeholder={tr("searchDevices")}
                className="h-8 pl-8 pr-8 [&::-webkit-search-cancel-button]:hidden" />
              {query && (
                <Button variant="ghost" size="xs" className="absolute inset-y-0 right-0 h-8 w-8 px-0"
                  aria-label={tr("clearDeviceSearch")} data-tip={tr("clearDeviceSearch")} onClick={() => { setQuery(""); searchInput.current?.focus(); }}>
                  <X className="size-3.5" />
                </Button>
              )}
            </div>
            <span className="tabular-nums">{tr("deviceCounts", remoteCount, onlineCount)}</span>
            <button
              type="button"
              aria-pressed={onlineOnly}
              onClick={() => setOnlineOnly((v) => !v)}
              className="h-7 rounded-md border border-light-border dark:border-dark-border px-2.5 text-xs hover:bg-light-surface-subtle dark:hover:bg-dark-surface-subtle aria-pressed:border-emerald-border dark:aria-pressed:border-online/30 aria-pressed:bg-online/10 aria-pressed:text-emerald-text dark:aria-pressed:text-online"
            >
              {tr("onlineOnly")}
            </button>
            {groups.length > 0 && (
              <div className="flex flex-wrap items-center gap-1 ml-2">
                <button
                  type="button"
                  aria-pressed={activeGroup === null}
                  onClick={() => setSelectedGroup(null)}
                  className={`h-7 px-2.5 rounded-md text-xs border ${
                    activeGroup === null
                      ? "bg-light-on-surface dark:bg-dark-on-surface text-light-surface dark:text-dark-surface border-transparent"
                      : "border-light-border dark:border-dark-border hover:bg-light-surface-subtle dark:hover:bg-dark-surface-subtle"
                  }`}
                >
                  {tr("all")}
                </button>
                {groups.map((g) => (
                  <button
                    key={g}
                    type="button"
                    aria-pressed={activeGroup === g}
                    onClick={() => setSelectedGroup(g)}
                    className={`h-7 px-2.5 rounded-md text-xs border ${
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
              <span>{batchUpdating ? tr("sending") : tr("updateAll", outdatedOnlineDesktops.length)}</span>
            </Button>
          )}
        </div>
      )}

      {loading && devices.length === 0 ? (
        <div role="status" className="device-grid grid gap-4">
          <span className="sr-only">{tr("loadingDevices")}</span>
          {[0, 1, 2].map(index => (
            <div key={index} aria-hidden="true" className="flex flex-col gap-3 rounded-lg border border-light-border bg-light-surface p-3.5 dark:border-dark-border dark:bg-dark-surface motion-safe:animate-pulse">
              <div className="h-32 rounded-md bg-light-surface-subtle dark:bg-dark-surface-subtle" />
              <div className="h-9 w-3/5 rounded-md bg-light-surface-subtle dark:bg-dark-surface-subtle" />
              <div className="mt-3 h-9 rounded-md bg-light-surface-subtle dark:bg-dark-surface-subtle" />
            </div>
          ))}
        </div>
      ) : !hasRemoteDevices ? (
        <div className="rounded-lg bg-light-surface dark:bg-dark-surface border border-light-border dark:border-dark-border p-12 text-center flex flex-col items-center gap-3">
          <Monitor className="w-8 h-8 text-light-muted-text dark:text-dark-muted-text" />
          <div className="section-title" role="status">{tr(loadFailed ? "couldNotLoadDevices" : "noRegisteredDevices")}</div>
          {loadFailed ? (
            <Button variant="secondary" size="sm" onClick={() => void onRefresh()}>{tr("retry")}</Button>
          ) : (
            <ol className="list-inside list-decimal space-y-1 text-left text-[13px] text-light-muted-text dark:text-dark-muted-text">
              <li>{tr("addRemoteDeviceStep")}</li>
              <li>{tr("enableRemoteDeviceStep")}</li>
            </ol>
          )}
        </div>
      ) : sortedDevices.length === 0 ? (
        <div className="flex flex-col items-center gap-3 py-10 text-center">
          <Search aria-hidden="true" className="size-7 text-light-muted-text dark:text-dark-muted-text" />
          <p role="status" className="secondary-text">{tr("noMatchingDevices")}</p>
          <Button variant="secondary" size="sm" onClick={() => {
            setQuery("");
            setOnlineOnly(false);
            setSelectedGroup(null);
            searchInput.current?.focus();
          }}>{tr("clearDeviceFilters")}</Button>
        </div>
      ) : (
        deviceSections.map(section => (
          <section key={section.label} aria-label={tr(section.label)} className="space-y-3">
            {(deviceSections.length > 1 || section.label === "mobileDevices") && <h2 className="secondary-text font-medium">{tr(section.label)}</h2>}
            <div className="device-grid grid gap-4 items-stretch">
              {section.devices.map((d, idx) => (
                <DeviceCard
                  key={d.id}
                  device={d}
                  index={idx}
                  mode={mode}
                  localDeviceId={localDeviceId}
                  serverVersion={serverVersion}
                  onlineCount={onlineHostCount}
                  forwardingCount={forwardingCounts.get(d.id)}
                  previewUrl={d.online && d.allow_remote_control ? previews[d.id] : undefined}
                  refreshingPreview={refreshingPreviewId === d.id}
                  menuOpen={menuOpenId === d.id}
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
                  favorite={Boolean(preferences[d.id]?.favorite)}
                  onToggleFavorite={() => {
                    setPreferences(updateDevicePreference(d.id, { favorite: !preferences[d.id]?.favorite }));
                    setMenuOpenId(null);
                  }}
                  onOpenTool={onOpenTool}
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
                  onRenameCancel={()=>{setRenameText(d.name); setRenamingId(null)}}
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
                    setMenuOpenId(null); setConfirmDeleteId(d.id);
                  }}
                  onRequestCommand={(action) => {
                    setConfirmDeleteId(null);
                    setMenuOpenId(null); setConfirmCmd({ id: d.id, action });
                  }}
                  onWake={() => void handleWake(d.id)}
                />
              ))}
            </div>
          </section>
        ))
      )}
      <ConfirmDialog open={!!target} danger={!confirmingUpdate} title={tr("confirmAction", action, target?.name)}
        description={confirmDeleteId ? tr("removeDeviceWarning") : confirmingUpdate ? remoteUpdateDescription : tr("disconnectWarning")}
        confirmLabel={action} onCancel={()=>{setConfirmDeleteId(null);setConfirmCmd(null)}}
        onConfirm={()=>{if(confirmDeleteId) void handleDelete(confirmDeleteId); else if(confirmCmd) void handleSendCommand(confirmCmd.id,confirmCmd.action)}}/>
    </div>
  );
}
