import { ForwardRulesContext } from "../hooks/usePortForwardStatus";
import { UpdatePolicyContext } from "../hooks/useUpdatePolicies";
import { devicePreferences, devicePreferencesEvent, updateDevicePreference } from "../lib/devicePreferences";
import type { HeadlessMode } from "../lib/toolWindow";
import { deviceSearchText } from "../components/devices/deviceSearch";
import { canScheduleUpdate } from "../components/devices/updateTaskActions";
import { isMobileOs } from "../lib/deviceOs";
import { tr } from "../i18n/index.ts";
import { useCallback, useContext, useEffect, useMemo, useRef, useState } from "react";
import { Download, Monitor, Search, X } from "lucide-react";
import { ApiError, createDeviceUpdateTask, deleteDevice, Device, fetchDeviceUpdateTask, getStoredToken, isDeviceOnline, sendDeviceCommand, updateDevice, wakeDevice } from "../lib/api";
import { ClientMode, getServerBaseUrl, invokeTauri } from "../lib/platform";
import { compareSemver } from "../lib/updater";
import { Button, ConfirmDialog, InlineFeedback, Input } from "../components/ui";
import { useVisiblePoll } from "../hooks/useVisiblePoll";
import { useDevicePreviews } from "../hooks/useDevicePreviews";
import { DeviceCard } from "../components/devices/DeviceCard";

const filterButtonClass = "block max-w-full truncate rounded-md px-2.5 text-xs [@media(any-pointer:coarse)]:min-h-10 [@media(any-pointer:coarse)]:min-w-10";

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
  onOpenTool: (device: Device, tool: HeadlessMode, notify?: (message: string) => void) => void;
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
  const forwarding = useContext(ForwardRulesContext);
  const local = mode === "desktop" ? devices.find(device => device.id === localDeviceId) : undefined;
  const [hostSessions, setHostSessions] = useState(0);
  const readHostSessions = useCallback(async (signal: AbortSignal) => {
    const count = await invokeTauri<number>("host_session_count");
    if (!signal.aborted && count != null) setHostSessions(count);
  }, []);
  useVisiblePoll(Boolean(local), 750, readHostSessions);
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
  const [wakingIds, setWakingIds] = useState(() => new Set<string>());
  const [selectedGroup, setSelectedGroup] = useState<string | null>(null);
  const [editingMetaId, setEditingMetaId] = useState<string | null>(null);
  const [metaGroup, setMetaGroup] = useState("");
  const [metaNotes, setMetaNotes] = useState("");

  const groups = useMemo(() => {
    const set = new Set<string>();
    for (const d of devices) {
      if (d !== local && d.group_name?.trim()) set.add(d.group_name.trim());
    }
    return Array.from(set).sort();
  }, [devices, local]);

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
    return () => {
      window.removeEventListener(devicePreferencesEvent, update);
    };
  }, []);
  // Sorting and search indexing depend on the device snapshot, not on every
  // keypress, menu transition or thumbnail response.
  const index = useMemo(() => devices.filter(d => d !== local)
    .sort((a, b) =>
      Number(Boolean(preferences[b.id]?.favorite)) - Number(Boolean(preferences[a.id]?.favorite)) ||
      (preferences[b.id]?.connectedAt ?? 0) - (preferences[a.id]?.connectedAt ?? 0) ||
      Number(isDeviceOnline(b)) - Number(isDeviceOnline(a)) ||
      a.name.localeCompare(b.name) || a.id.localeCompare(b.id),
    )
    .map(device => ({ device, mobile: isMobileOs(device.os), text: deviceSearchText(device) })),
  [devices, local, preferences]);
  const hasRemoteDevices = index.length > 0;
  const term = query.trim().toLowerCase();
  const deviceSections = useMemo(() => {
    const computers: Device[] = [];
    const phones: Device[] = [];
    for (const { device, mobile, text } of index) {
      if ((onlineOnly && !isDeviceOnline(device)) ||
          (activeGroup !== null && device.group_name?.trim() !== activeGroup) ||
          (term && !text.includes(term))) continue;
      (mobile ? phones : computers).push(device);
    }
    return [
      { label: "computerDevices" as const, devices: computers },
      { label: "mobileDevices" as const, devices: phones },
    ].filter(section => section.devices.length > 0);
  }, [index, onlineOnly, activeGroup, term]);

  const previews = useDevicePreviews(devices);

  const showDeviceStatus = (id: string, text: string, error = false) => {
    const status = { text, error };
    setCommandStatus((prev) => ({ ...prev, [id]: status }));
    window.setTimeout(() => {
      setCommandStatus((prev) => {
        if (prev[id] !== status) return prev;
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

  const pendingCommands = useRef(new Set<string>());
  const policies = useContext(UpdatePolicyContext);
  const byDevice = useMemo(() => new Map(policies?.snapshot?.devices.map(item => [item.device_id, item])),
    [policies?.snapshot?.devices]);
  const handleSendCommand = async (id: string, action: "update" | "reboot" | "shutdown") => {
    setMenuOpenId(null);
    setConfirmDeleteId(null);
    setConfirmCmd(null);
    if (pendingCommands.current.has(id)) return;
    pendingCommands.current.add(id);
    try {
      if (action === "update") {
        const token = getStoredToken();
        const server = getServerBaseUrl();
        const current = await fetchDeviceUpdateTask(id);
        if (token !== getStoredToken() || server !== getServerBaseUrl()) return;
        if (current && (current.device_id !== id || !canScheduleUpdate(current.status))) {
          showDeviceStatus(id, tr("updateTaskReviewRequired"), true);
          void policies?.refresh();
          return;
        }
        const task = await createDeviceUpdateTask(id);
        showDeviceStatus(id, tr("remoteUpdateRequested", task.target_version));
      } else {
        await sendDeviceCommand(id, action);
        showDeviceStatus(id, tr(action === "reboot" ? "restartRequested" : "shutdownRequested"));
      }
    } catch (err) {
      const message = err instanceof ApiError ? err.message : tr("commandFailed");
      showDeviceStatus(id, message, true);
    } finally {
      pendingCommands.current.delete(id);
    }
  };

  const handleWake = async (id: string) => {
    if (wakingIds.has(id)) return;
    setWakingIds(prev => new Set(prev).add(id));
    try {
      await wakeDevice(id);
      showDeviceStatus(id, tr("wakePacketSent"));
    } catch (err) {
      showDeviceStatus(id, err instanceof ApiError ? err.message : tr("wakeFailed"), true);
    } finally {
      setWakingIds(prev => {
        const next = new Set(prev);
        next.delete(id);
        return next;
      });
    }
  };

  const remoteCount = devices.length - Number(Boolean(local));
  const onlineCount = devices.filter(device => device !== local && isDeviceOnline(device)).length;
  const onlineHostCount = useMemo(() => devices.filter(d => d.online && !isMobileOs(d.os)).length, [devices]);
  const outdatedOnlineDesktops = useMemo(() => {
    if (!serverVersion || policies?.loadError) return [];
    return devices.filter(
      (d) =>
        d.online &&
        d.allow_remote_control &&
        d.id !== localDeviceId &&
        !isMobileOs(d.os) &&
        byDevice.has(d.id) && canScheduleUpdate(byDevice.get(d.id)?.latest_update_task_status) &&
        Boolean(d.version) &&
        compareSemver(serverVersion, d.version!) > 0,
    );
  }, [devices, serverVersion, localDeviceId, byDevice, policies?.loadError]);

  const [batchUpdating, setBatchUpdating] = useState(false);
  const handleBatchUpdate = async () => {
    if (batchUpdating || outdatedOnlineDesktops.length === 0) return;
    setBatchUpdating(true);
    try {
      const token = getStoredToken();
      const server = getServerBaseUrl();
      const queue = outdatedOnlineDesktops.values();
      const worker = async () => {
        for (const device of queue) {
          if (token !== getStoredToken() || server !== getServerBaseUrl()) return;
          await handleSendCommand(device.id, "update");
        }
      };
      await Promise.all(Array.from({ length: Math.min(4, outdatedOnlineDesktops.length) }, worker));
    } finally {
      setBatchUpdating(false);
    }
  };

  const target = devices.find(device => device.id === (confirmDeleteId ?? confirmCmd?.id));
  const confirmingUpdate = confirmCmd?.action === "update";
  const policy = target && !policies?.loadError ? byDevice.get(target.id) : undefined;
  const policyMessage = tr(policies?.loadError ?? (policies?.snapshot ? "updatePolicyMissing" : "updatePolicyLoading"));
  const remoteUpdateDescription = [
    tr("remoteUpdateWarning"),
    policy && tr("remoteUpdateChannel", tr(policy.effective_update_channel === "preview" ? "previewChannel" : "stableChannel")),
  ].filter(Boolean).join(" ");
  const action = confirmDeleteId ? tr("remove")
    : confirmingUpdate ? tr("remoteUpdate") : confirmCmd?.action === "shutdown" ? tr("shutDown") : tr("restart");
  return (
    <div className="flex flex-col gap-5">
      {local && (
        <div className="flex flex-wrap items-center gap-x-3 gap-y-2 rounded-lg border border-light-border px-3 py-2 text-xs dark:border-dark-border">
          <span className={`size-2 rounded-full ${local.online ? "bg-online" : "bg-light-muted-text"}`} aria-hidden />
          <strong className="min-w-0 truncate font-medium" data-tip={local.name} data-tip-truncate>{tr("thisDevice")} · {local.name}</strong>
          <span className="secondary-text">{tr(hostSessions > 0 ? "hostSessionControlling" : local.online ? local.allow_remote_control ? "hostReadyForConnections" : "hostingDisabled" : "offline")}</span>
          {local.online && local.cpu_percent != null && <span className="secondary-text tabular-nums">CPU {local.cpu_percent}%</span>}
          {local.online && local.mem_percent != null && <span className="secondary-text tabular-nums">RAM {local.mem_percent}%</span>}
          {local.version && <span className="secondary-text font-mono">v{local.version}</span>}
          <Button size="xs" variant="ghost" className="ml-auto" onClick={onOpenHostSettings}>{tr("hostSettings")}</Button>
        </div>
      )}
      {hasRemoteDevices && (
        <div className="flex flex-wrap items-center justify-between gap-2 text-[12px] text-light-muted-text dark:text-dark-muted-text">
          <div className="flex min-w-0 flex-wrap items-center gap-2 max-sm:w-full">
            <div className="relative w-full sm:w-44">
              <Search aria-hidden="true" className="pointer-events-none absolute left-2.5 top-1/2 size-3.5 -translate-y-1/2" />
              <Input ref={searchInput} value={query} onChange={event => setQuery(event.target.value)} type="search"
                aria-label={tr("searchDevices")} placeholder={tr("searchDevices")} data-tip={tr("deviceSearchHint")}
                className="h-8 pl-8 pr-10 [@media(pointer:coarse)]:h-10 [&::-webkit-search-cancel-button]:hidden" />
              {query && (
                <Button variant="ghost" size="xs" className="absolute inset-y-px right-px h-auto min-h-0 w-8 px-0"
                  aria-label={tr("clearDeviceSearch")} data-tip={tr("clearDeviceSearch")} onClick={() => { setQuery(""); searchInput.current?.focus(); }}>
                  <X className="size-3.5" />
                </Button>
              )}
            </div>
            <span className="tabular-nums max-sm:mr-auto">{tr("deviceCounts", remoteCount, onlineCount)}</span>
            <Button
              size="xs"
              aria-pressed={onlineOnly}
              onClick={() => setOnlineOnly((v) => !v)}
              className={`${filterButtonClass} aria-pressed:border-emerald-border dark:aria-pressed:border-online/30 aria-pressed:bg-online/10 aria-pressed:text-emerald-text dark:aria-pressed:text-online`}
            >
              {tr("onlineOnly")}
            </Button>
            {groups.length > 0 && (
              <div className="flex min-w-0 max-w-full flex-wrap items-center gap-1 max-sm:w-full sm:pl-2">
                <Button
                  size="xs"
                  variant={activeGroup === null ? "primary" : "secondary"}
                  aria-pressed={activeGroup === null}
                  onClick={() => setSelectedGroup(null)}
                  className={filterButtonClass}
                >
                  {tr("all")}
                </Button>
                {groups.map((g) => (
                  <Button
                    key={g}
                    size="xs"
                    variant={activeGroup === g ? "primary" : "secondary"}
                    data-tip={g}
                    data-tip-truncate
                    aria-pressed={activeGroup === g}
                    onClick={() => setSelectedGroup(g)}
                    className={filterButtonClass}
                  >
                    {g}
                  </Button>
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

      {loadFailed && (
        <div className="flex flex-wrap items-center justify-between gap-3 rounded-lg border border-border bg-card px-4 py-3">
          <InlineFeedback tone="error" className="text-sm">
            {tr(hasRemoteDevices ? "deviceRefreshFailed" : "couldNotLoadDevices")}
          </InlineFeedback>
          <Button size="sm" onClick={() => void onRefresh()}>{tr("retry")}</Button>
        </div>
      )}
      {loading && !hasRemoteDevices ? (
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
      ) : !hasRemoteDevices ? !loadFailed && (
        <div className="rounded-lg bg-light-surface dark:bg-dark-surface border border-light-border dark:border-dark-border p-12 text-center flex flex-col items-center gap-3">
          <Monitor className="w-8 h-8 text-light-muted-text dark:text-dark-muted-text" />
          <div className="section-title" role="status">{tr("noRegisteredDevices")}</div>
          <ol className="list-inside list-decimal space-y-1 text-left text-[13px] text-light-muted-text dark:text-dark-muted-text">
            <li>{tr("addRemoteDeviceStep")}</li>
            <li>{tr("enableRemoteDeviceStep")}</li>
          </ol>
        </div>
      ) : deviceSections.length === 0 ? (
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
                  menuOpen={menuOpenId === d.id}
                  commandStatus={commandStatus[d.id]}
                  renaming={renamingId === d.id}
                  renameText={renameText}
                  editingMeta={editingMetaId === d.id}
                  metaGroup={metaGroup}
                  metaNotes={metaNotes}
                  waking={wakingIds.has(d.id)}
                  policy={policies?.loadError ? undefined : byDevice.get(d.id)}
                  policyMessage={policyMessage}
                  onRegisterEl={previews.watch}
                  onConnect={onConnect}
                  favorite={Boolean(preferences[d.id]?.favorite)}
                  onToggleFavorite={() => {
                    setPreferences(updateDevicePreference(d.id, { favorite: !preferences[d.id]?.favorite }));
                    setMenuOpenId(null);
                  }}
                  onOpenTool={(device, tool) => onOpenTool(device, tool, message => showDeviceStatus(device.id, message, true))}
                  onRefreshPreview={previews.refresh}
                  onMenuChange={open => {
                    if (open) {
                      setConfirmDeleteId(null);
                      setConfirmCmd(null);
                    }
                    setMenuOpenId(current => open ? d.id : current === d.id ? null : current);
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
