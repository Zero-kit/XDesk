import { readBrowserStorage, writeBrowserStorage } from "../lib/browserStorage.ts";
import { createContext, useCallback, useEffect, useRef, useState } from "react";
import { ApiError, bindUpdateDevice, fetchUpdatePolicies, getStoredToken, reportUpdatePolicy, type LocalDeviceIdentity, type PolicyChannel, type UpdatePolicies } from "../lib/api";
import { getServerBaseUrl, invokeTauri, localPlatform } from "../lib/platform";
import { sameRows } from "../lib/sameRows";
import { APP_VERSION } from "../lib/product";
import { getUpdateChannel, type UpdateChannel } from "../lib/updater";

export const UpdateChannelContext = createContext<{
  channel: UpdateChannel;
  disabled: boolean;
  select: (channel: UpdateChannel) => void;
} | null>(null);

interface AppliedPolicy {
  epoch: string;
  revision: number;
  channel: PolicyChannel;
}

function readAppliedPolicy(key: string): AppliedPolicy | null {
  try {
    return JSON.parse(readBrowserStorage(key) ?? "null");
  } catch {
    return null;
  }
}

export function useUpdatePolicies(userId: string | undefined, desktopIdentity: LocalDeviceIdentity | undefined, identityError: string) {
  const desktopDeviceId = desktopIdentity?.id;
  const [bindingError, setBindingError] = useState("");
  const [loadError, setLoadError] = useState<"updatePolicyUnsupported" | "updatePolicyAccessDenied" | "updatePolicyLoadFailed">();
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
      if (token !== getStoredToken() || id !== requestId.current) return;
      if (!Array.isArray(policies.devices)) {
        setLoadError("updatePolicyLoadFailed");
        return;
      }
      setLoadError(undefined);
      if (desktopIdentity && !policies.local_device_id && policies.devices.some(device => device.device_id === desktopDeviceId)) {
        try {
          policies = await bindUpdateDevice(desktopIdentity);
        } catch (error) {
          if (token === getStoredToken() && id === requestId.current) {
            setBindingError(error instanceof Error ? error.message : String(error));
            setSnapshot(policies);
          }
          return;
        }
      }
      if (token !== getStoredToken() || id !== requestId.current) return;
      const target = policies.devices.find(device => desktopDeviceId && device.device_id === policies.local_device_id && device.device_id === desktopDeviceId);
      if (target) {
        const applied = readAppliedPolicy(key);
        if (!applied || target.update_policy_epoch !== applied.epoch || target.update_channel_rev > applied.revision) {
          const next = { epoch: target.update_policy_epoch, revision: target.update_channel_rev, channel: target.effective_update_channel };
          writeBrowserStorage(key, JSON.stringify(next));
          setChannel(next.channel);
        } else {
          setChannel(applied.channel);
        }
      }
      setBindingError("");
      setSnapshot(previous => previous && previous.local_device_id === policies.local_device_id &&
        previous.account_update_channel === policies.account_update_channel &&
        sameRows(previous.devices, policies.devices) ? previous : policies);
    } catch (error) {
      if (token !== getStoredToken() || id !== requestId.current) return;
      const status = error instanceof ApiError ? error.status : undefined;
      setLoadError(status === 404 || status === 405 || status === 501 ? "updatePolicyUnsupported"
        : status === 401 || status === 403 ? "updatePolicyAccessDenied" : "updatePolicyLoadFailed");
    }
  }, [userId, desktopIdentity, desktopDeviceId, key]);

  useEffect(() => {
    setSnapshot(undefined);
    setLoadError(undefined);
    setBindingError("");
    setChannel(getUpdateChannel());
    void refresh();
    return () => { requestId.current++; };
  }, [refresh]);

  useEffect(() => {
    if (!local) return;
    const applied = readAppliedPolicy(key);
    if (!applied || applied.epoch !== local.update_policy_epoch || applied.revision !== local.update_channel_rev) return;
    const token = getStoredToken();
    receipts.current = receipts.current.then(async () => {
      const installer = localPlatform() === "linux" ? await invokeTauri<string>("update_installer_suffix") ?? "" : "";
      if (local.reported_update_channel_rev === applied.revision && local.reported_update_channel === applied.channel &&
          local.reported_update_version === APP_VERSION && (local.reported_update_installer ?? "") === installer) return;
      const latest = readAppliedPolicy(key);
      if (token !== getStoredToken() || latest?.epoch !== applied.epoch ||
          latest.revision !== applied.revision || latest.channel !== applied.channel) return;
      await reportUpdatePolicy(applied.channel, applied.revision, APP_VERSION, installer);
    }).catch(() => {});
  }, [key, local, channel]);

  function select(next: PolicyChannel) {
    if (!local || local.update_channel_locked) return;
    const applied = readAppliedPolicy(key);
    if (!applied || applied.epoch !== local.update_policy_epoch || applied.revision !== local.update_channel_rev) return;
    writeBrowserStorage(key, JSON.stringify({ ...applied, channel: next }));
    setChannel(next);
  }

  return { snapshot, loadError, refresh, channel, local, select, bindingError: identityError || bindingError };
}

export const UpdatePolicyContext = createContext<ReturnType<typeof useUpdatePolicies> | null>(null);
