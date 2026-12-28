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
          if (local.reported_update_channel_rev !== local.update_channel_rev ||
              local.reported_update_channel !== channel) return;
          if (task.channel !== channel) {
            await reportDeviceUpdateTask(task.id, "failed", "", "update_task_channel_mismatch");
            return;
          }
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
          } catch (error) {
            startedTasks.current.delete(task.id);
            const code = error instanceof Error ? error.message : error;
            if (code !== "update_task_server_connection_failed" || !stillCurrent()) return;
            // A transport error can happen before or after the claim reaches the server.
            const current = await fetchDeviceUpdateTask();
            if (!stillCurrent() || current?.id !== task.id || current.status !== "pending") return;
            await reportDeviceUpdateTask(task.id, "failed", "", code);
            localStorage.removeItem(marker);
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
  }, [local?.device_id, local?.update_channel_rev, local?.effective_update_channel, local?.reported_update_channel_rev, local?.reported_update_channel, channel, enabled]);
}
