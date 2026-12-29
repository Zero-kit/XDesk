import { useCallback, useEffect, useRef, useState } from "react";
import type { MacPermissions, WinServiceStatus } from "../lib/hostStatus";
import { invokeTauri, localPlatform } from "../lib/platform";

type MacGrant = "screen" | "accessibility" | "both";

export interface MacAccess {
  permissions: MacPermissions | null;
  refresh: (kind?: MacGrant) => Promise<void>;
}

export function useHostRuntime(enabled: boolean, hostAllowed: boolean) {
  const [hostRunning, setHostRunning] = useState<boolean | null>(null);
  const [winSvc, setWinSvc] = useState<WinServiceStatus | null>(null);
  const [permissions, setPermissions] = useState<MacPermissions | null>(null);
  const checkingMac = enabled && hostAllowed && localPlatform() === "macos";
  const request = useRef(0);
  const refresh = useCallback(async (kind?: MacGrant) => {
    const id = ++request.current;
    const result = kind
      ? await invokeTauri<MacPermissions>("request_macos_permission", { kind })
      : await invokeTauri<MacPermissions>("get_macos_permissions");
    if (id !== request.current) return;
    // A failed IPC read cannot establish capture or input readiness.
    const next = result?.supported ? result : null;
    setPermissions(old => old?.screen_recording === next?.screen_recording &&
      old?.accessibility === next?.accessibility ? old : next);
  }, []);
  useEffect(() => {
    if (!enabled) return;
    let cancelled = false;
    let busy = false;
    const check = async () => {
      if (busy || document.hidden) return;
      busy = true;
      const platform = localPlatform();
      const service = platform === "windows" ? await invokeTauri<WinServiceStatus>("get_windows_service_status") : null;
      const [running] = await Promise.all([
        service?.running || invokeTauri<boolean>("host_agent_running"),
        checkingMac ? refresh() : undefined,
      ]);
      if (!cancelled) {
        setHostRunning(running);
        setWinSvc(prev => prev?.running === service?.running && prev?.installed === service?.installed ? prev : service);
      }
      busy = false;
    };
    void check();
    const timer = window.setInterval(check, 5000);
    window.addEventListener("focus", check);
    document.addEventListener("visibilitychange", check);
    return () => {
      cancelled = true;
      ++request.current;
      setPermissions(null);
      window.clearInterval(timer);
      window.removeEventListener("focus", check);
      document.removeEventListener("visibilitychange", check);
    };
  }, [enabled, checkingMac, refresh]);

  const macAccess = checkingMac ? { permissions, refresh } : undefined;
  const hostNeedsSetup = checkingMac ? !permissions?.screen_recording || !permissions.accessibility : Boolean(winSvc && !winSvc.running);
  return { hostRunning, setHostRunning, winSvc, setWinSvc, hostNeedsSetup, macAccess };
}
