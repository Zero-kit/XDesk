import { useEffect, useRef } from "react";
import { fetchDeviceUpdateTask, getStoredToken, reportDeviceUpdateTask, type DeviceUpdatePolicy, type PolicyChannel } from "../lib/api";
import { getServerBaseUrl, invokeTauriStrict } from "../lib/platform";
import { APP_VERSION } from "../lib/product";
import { checkForUpdates, compareSemver } from "../lib/updater";

export function useRemoteDesktopUpdate(local: DeviceUpdatePolicy | undefined, channel: PolicyChannel, enabled: boolean) {
  const running = useRef(false);
  const startedTasks = useRef(new Set<string>());
  useEffect(() => {
    if (!enabled || !local) return;
    let live = true;
    let timer = 0;
    const poll = async () => {
      const token = getStoredToken();
      const server = getServerBaseUrl();
      const stillCurrent = () => live && getStoredToken() === token && getServerBaseUrl() === server;
      try {
        if (running.current || !token) return;
        running.current = true;
        try {
          const task = await fetchDeviceUpdateTask();
          if (!stillCurrent() || !task || task.device_id !== local.device_id) return;
          const marker = `xdesk_remote_update:${JSON.stringify([server, local.device_id])}`;
          if (task.status === "installing" && task.target_version === APP_VERSION && localStorage.getItem(marker) === task.id) {
            await reportDeviceUpdateTask(task.id, "succeeded", APP_VERSION);
            localStorage.removeItem(marker);
            return;
          }
          if (task.status !== "pending" || startedTasks.current.has(task.id)) return;
          if (task.channel !== local.effective_update_channel || task.policy_rev !== local.update_channel_rev) {
            await reportDeviceUpdateTask(task.id, "failed", "", "The device update policy changed.");
            return;
          }
          if (task.channel !== channel) return;
          if (compareSemver(APP_VERSION, task.target_version) >= 0) {
            await reportDeviceUpdateTask(task.id, "satisfied", APP_VERSION);
            return;
          }
          const release = await checkForUpdates(undefined, channel);
          if (!stillCurrent()) return;
          if (!release.hasUpdate || release.latestVersion !== task.target_version || release.downloadUrl !== task.asset_url) {
            await reportDeviceUpdateTask(task.id, "failed", "", "The scheduled installer is unavailable for this device.");
            return;
          }
          localStorage.setItem(marker, task.id);
          startedTasks.current.add(task.id);
          try {
            await invokeTauriStrict("install_update", { url: task.asset_url, preview: channel === "preview",
              remoteTask: { id: task.id, sha256: task.asset_sha256, server, token } });
          } catch {
            // Native code reports failures after it claims the task. Show the
            // server's current state before trying again if the claim failed.
            startedTasks.current.delete(task.id);
          }
        } finally {
          running.current = false;
        }
      } catch {
        // The user may run an older server, or lose connectivity between polls.
      } finally {
        if (live) timer = window.setTimeout(poll, 5000);
      }
    };
    const wake = () => {
      if (running.current) return;
      window.clearTimeout(timer);
      void poll();
    };
    window.addEventListener("xdesk:update-task", wake);
    void poll();
    return () => {
      live = false;
      window.clearTimeout(timer);
      window.removeEventListener("xdesk:update-task", wake);
    };
  }, [local?.device_id, local?.update_channel_rev, local?.effective_update_channel, channel, enabled]);
}
