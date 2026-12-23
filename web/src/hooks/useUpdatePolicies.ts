import { createContext, useCallback, useEffect, useRef, useState } from "react";
import { bindUpdateDevice, fetchUpdatePolicies, getStoredToken, reportUpdatePolicy, type PolicyChannel, type UpdatePolicies } from "../lib/api";
import { getServerBaseUrl } from "../lib/platform";
import { APP_VERSION } from "../lib/product";
import { getUpdateChannel } from "../lib/updater";

interface AppliedPolicy {
  epoch: string;
  revision: number;
  channel: PolicyChannel;
}

function readAppliedPolicy(key: string): AppliedPolicy | null {
  try {
    return JSON.parse(localStorage.getItem(key) ?? "null");
  } catch {
    return null;
  }
}

export function useUpdatePolicies(userId: string | undefined, desktopDeviceId: string | undefined) {
  const [snapshot, setSnapshot] = useState<UpdatePolicies>();
  const [channel, setChannel] = useState(getUpdateChannel);
  const requestId = useRef(0);
  const receipts = useRef(Promise.resolve());
  const key = `xdesk_applied_update_policy:${JSON.stringify([getServerBaseUrl(), userId, desktopDeviceId])}`;
  const local = snapshot?.devices.find(device => desktopDeviceId && device.device_id === snapshot.local_device_id && device.device_id === desktopDeviceId);

  const refresh = useCallback(async () => {
    if (!userId) return;
    const id = ++requestId.current;
    const token = getStoredToken();
    try {
      let policies = await fetchUpdatePolicies();
      if (!Array.isArray(policies.devices) || token !== getStoredToken() || id !== requestId.current) return;
      if (desktopDeviceId && !policies.local_device_id && policies.devices.some(device => device.device_id === desktopDeviceId)) {
        policies = await bindUpdateDevice(desktopDeviceId);
      }
      if (token !== getStoredToken() || id !== requestId.current) return;
      const target = policies.devices.find(device => desktopDeviceId && device.device_id === policies.local_device_id && device.device_id === desktopDeviceId);
      if (target) {
        const applied = readAppliedPolicy(key);
        if (!applied || target.update_policy_epoch !== applied.epoch || target.update_channel_rev > applied.revision) {
          const next = { epoch: target.update_policy_epoch, revision: target.update_channel_rev, channel: target.effective_update_channel };
          localStorage.setItem(key, JSON.stringify(next));
          setChannel(next.channel);
        } else {
          setChannel(applied.channel);
        }
      }
      setSnapshot(policies);
    } catch {
      // Reconnect, foreground and polling all retry policy synchronization.
    }
  }, [userId, desktopDeviceId, key]);

  useEffect(() => {
    setSnapshot(undefined);
    setChannel(getUpdateChannel());
    void refresh();
    return () => { requestId.current++; };
  }, [refresh]);

  useEffect(() => {
    if (!local) return;
    const applied = readAppliedPolicy(key);
    if (!applied || applied.epoch !== local.update_policy_epoch || applied.revision !== local.update_channel_rev) return;
    if (local.reported_update_channel_rev === applied.revision && local.reported_update_channel === applied.channel &&
        local.reported_update_version === APP_VERSION) return;
    const token = getStoredToken();
    receipts.current = receipts.current.then(async () => {
      const latest = readAppliedPolicy(key);
      if (token !== getStoredToken() || latest?.epoch !== applied.epoch ||
          latest.revision !== applied.revision || latest.channel !== applied.channel) return;
      await reportUpdatePolicy(applied.channel, applied.revision, APP_VERSION);
    }).catch(() => {});
  }, [key, local, channel]);

  function select(next: PolicyChannel) {
    if (!local || local.update_channel_locked) return;
    const applied = readAppliedPolicy(key);
    if (!applied || applied.epoch !== local.update_policy_epoch || applied.revision !== local.update_channel_rev) return;
    localStorage.setItem(key, JSON.stringify({ ...applied, channel: next }));
    setChannel(next);
  }

  return { snapshot, refresh, channel, local, select };
}

export const UpdatePolicyContext = createContext<ReturnType<typeof useUpdatePolicies> | null>(null);
