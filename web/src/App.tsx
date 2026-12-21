import { tr, locale, subscribeLanguage, languageSnapshot } from "./i18n/index.ts";
import { useSyncExternalStore, useEffect, useRef, useState } from "react";
import { AppShell, NavTab } from "./components/AppShell";
import {
  ApiError,
  Device,
  fetchDevices,
  fetchHealth,
  fetchICE,
  fetchMe,
  getOrCreateLocalDeviceId,
  getStoredToken,
  HealthInfo,
  registerDevice,
  setStoredToken,
  SignalingSocket,
  updateDevice,
  User,
} from "./lib/api";
import { getClientMode, getServerBaseUrl, invokeTauri } from "./lib/platform";
import {
  ControllerPreferences,
  loadControllerPrefs,
  loadLocalHostFallback,
  LocalHostConfig,
  saveControllerPrefs,
  PREFS_KEY,
  saveLocalHostFallback,
} from "./lib/prefs";
import { applyTheme, getSavedTheme, ThemeMode } from "./lib/theme";
import { APP_VERSION } from "./lib/product";
import { HeadlessMode } from "./hooks/useHeadlessSession";
import { AccountPage } from "./pages/AccountPage";
import { AuditLogsPage } from "./pages/AuditLogsPage";
import { DevicesPage } from "./pages/DevicesPage";
import { HeadlessPage } from "./pages/HeadlessPage";
import { LocalHostPage } from "./pages/LocalHostPage";
import { LoginPage } from "./pages/LoginPage";
import { StreamInputPage } from "./pages/StreamInputPage";
import { StreamPage } from "./pages/StreamPage";

export function App() {
  useSyncExternalStore(subscribeLanguage, languageSnapshot);
  const mode = getClientMode();
  const language = locale();
  const [streamDeviceId] = useState<string | null>(() => {
    if (typeof window === "undefined") return null;
    const fromQuery = new URLSearchParams(window.location.search).get("stream");
    if (fromQuery) return fromQuery;
    const injected = (window as unknown as { __XDESK_STREAM_DEVICE_ID__?: string })
      .__XDESK_STREAM_DEVICE_ID__;
    return injected && injected.trim() ? injected.trim() : null;
  });
  const [toolWindowTarget] = useState<{ deviceId: string; tool: HeadlessMode } | null>(() => {
    if (typeof window === "undefined") return null;
    const qs = new URLSearchParams(window.location.search);
    const workspaceId = qs.get("workspace");
    if (workspaceId) return { deviceId: workspaceId, tool: "workspace" };
    const filesId = qs.get("files");
    if (filesId) return { deviceId: filesId, tool: "files" };
    const termId = qs.get("terminal");
    if (termId) return { deviceId: termId, tool: "terminal" };
    const w = window as unknown as {
      __XDESK_TOOL_DEVICE_ID__?: string;
      __XDESK_TOOL_MODE__?: string;
    };
    if (w.__XDESK_TOOL_DEVICE_ID__?.trim() && (w.__XDESK_TOOL_MODE__ === "files" || w.__XDESK_TOOL_MODE__ === "terminal" || w.__XDESK_TOOL_MODE__ === "workspace")) {
      return { deviceId: w.__XDESK_TOOL_DEVICE_ID__.trim(), tool: w.__XDESK_TOOL_MODE__ };
    }
    return null;
  });
  const isSubWindow = Boolean(streamDeviceId || toolWindowTarget);
  useEffect(() => {
    if (mode === "desktop" && !isSubWindow) void invokeTauri("set_language", { language });
  }, [mode, isSubWindow, language]);
  const [theme, setTheme] = useState<ThemeMode>(() => getSavedTheme());
  const [health, setHealth] = useState<HealthInfo | null>(null);
  const [user, setUser] = useState<User | null>(null);
  const [authReady, setAuthReady] = useState(false);
  const [activeTab, setActiveTab] = useState<NavTab>("devices");
  const [devices, setDevices] = useState<Device[]>([]);
  const [iceServers, setIceServers] = useState<RTCIceServer[]>([
    { urls: "stun:stun.l.google.com:19302" },
  ]);
  const [prefs, setPrefs] = useState<ControllerPreferences>(() => loadControllerPrefs());
  const [hostConfig, setHostConfig] = useState<LocalHostConfig>(() => loadLocalHostFallback());
  const [hostRunning, setHostRunning] = useState<boolean | null>(null);
  useEffect(() => {
    if (mode !== "desktop" || isSubWindow || !user) return;
    let cancelled = false;
    let busy = false;
    const check = async () => {
      if (busy || document.hidden) return;
      busy = true;
      const running = await invokeTauri<boolean>("host_agent_running");
      if (!cancelled) setHostRunning(running);
      busy = false;
    };
    setHostRunning(null);
    void check();
    const timer = window.setInterval(check, 5000);
    window.addEventListener("focus", check);
    document.addEventListener("visibilitychange", check);
    return () => {
      cancelled = true;
      window.clearInterval(timer);
      window.removeEventListener("focus", check);
      document.removeEventListener("visibilitychange", check);
    };
  }, [mode, isSubWindow, user, hostConfig.allow_remote_control]);

  const [activeStreamDevice, setActiveStreamDevice] = useState<Device | null>(null);
  const [activeToolTarget, setActiveToolTarget] = useState<{ device: Device; tool: HeadlessMode } | null>(null);
  const localDeviceId = getOrCreateLocalDeviceId();
  const ctrlSocketRef = useRef<SignalingSocket | null>(null);

  useEffect(() => {
    applyTheme(theme);
  }, [theme]);

  const refreshHealth = async () => {
    try {
      const h = await fetchHealth();
      setHealth(h);
    } catch {
      setHealth(null);
    }
  };

  useEffect(() => {
    let cancelled = false;
    let retryTimer: number | null = null;

    const loadHealthAndAuth = async () => {
      await refreshHealth();

      const tauriCfg = await invokeTauri<LocalHostConfig>("get_host_config");
      if (!cancelled && tauriCfg) {
        setHostConfig(tauriCfg);
      }

      const attemptRestore = async (): Promise<void> => {
        if (cancelled) return;
        if (!getStoredToken()) {
          setAuthReady(true);
          return;
        }
        try {
          const me = await fetchMe();
          if (cancelled) return;
          setUser(me.user);
          setAuthReady(true);
          const iceRes = await fetchICE().catch(() => null);
          if (!cancelled && iceRes?.ice_servers?.length) {
            setIceServers(iceRes.ice_servers);
          }
        } catch (err) {
          if (cancelled) return;
          if (err instanceof ApiError && err.status === 401) {
            setStoredToken("");
            setAuthReady(true);
            return;
          }
          // Network or 5xx error during server restart: keep the saved token and retry automatically.
          setAuthReady(true);
          retryTimer = window.setTimeout(() => {
            void refreshHealth();
            void attemptRestore();
          }, 3000);
        }
      };

      await attemptRestore();
    };
    void loadHealthAndAuth();

    return () => {
      cancelled = true;
      if (retryTimer !== null) {
        window.clearTimeout(retryTimer);
      }
    };
  }, []);

  const refreshDevices = async () => {
    try {
      const res = await fetchDevices();
      setDevices(res.devices);
    } catch {
      // ignore
    }
  };

  useEffect(() => {
    if (!user) return;
    void refreshDevices();
    void fetchICE()
      .then((res) => {
        if (res.ice_servers?.length) setIceServers(res.ice_servers);
      })
      .catch(() => {});

    // Desktop main window auto-registers this machine and starts the managed background xdesk-host sidecar.
    // Secondary ?stream=... windows skip host registration so they don't spawn a competing host agent.
    if (mode === "desktop" && !isSubWindow) {
      void (async () => {
        const fallbackName = navigator.userAgent.includes("Mac") ? "Mac" : "Desktop";
        const devInfo = await invokeTauri<{ hostname: string; os: string }>("get_device_info");
        const localName = devInfo?.hostname || fallbackName;
        await registerDevice({
          id: localDeviceId,
          name: localName,
          os: devInfo?.os,
          version: APP_VERSION,
          allow_remote_control: hostConfig.allow_remote_control,
        });
        await refreshDevices();

        if (hostConfig.allow_remote_control) {
          void invokeTauri("start_host_agent", {
            token: getStoredToken(),
            deviceId: localDeviceId,
            deviceName: localName,
            serverUrl: getServerBaseUrl(),
          });
        }
      })();
    }

    const sock = new SignalingSocket("controller");
    ctrlSocketRef.current = sock;
    sock.onMessage((msg) => {
      if (msg.type === "ws.ready") {
        void refreshDevices();
        void refreshHealth();
        void fetchICE()
          .then((res) => {
            if (res.ice_servers?.length) setIceServers(res.ice_servers);
          })
          .catch(() => {});
      } else if (msg.type === "device.status") {
        void refreshDevices();
      } else if (
        msg.type === "device.command" &&
        mode === "desktop" &&
        !isSubWindow &&
        msg.device_id === localDeviceId
      ) {
        const action = (msg.payload as { action?: string } | undefined)?.action;
        if (action === "update") {
          window.dispatchEvent(new CustomEvent("xdesk:remote-update"));
        }
      }
    });
    sock.connect();

    let pollTimer: number | null = null;
    const refreshAll = () => {
      void refreshDevices();
      void refreshHealth();
    };
    const onVisibility = () => {
      if (document.visibilityState === "visible") {
        refreshAll();
      }
    };
    if (!isSubWindow) {
      window.addEventListener("focus", refreshAll);
      document.addEventListener("visibilitychange", onVisibility);
      pollTimer = window.setInterval(() => {
        if (document.visibilityState === "visible") {
          refreshAll();
        }
      }, 15_000);
    }

    return () => {
      if (!isSubWindow) {
        window.removeEventListener("focus", refreshAll);
        document.removeEventListener("visibilitychange", onVisibility);
      }
      if (pollTimer !== null) {
        window.clearInterval(pollTimer);
      }
      sock.close();
      ctrlSocketRef.current = null;
    };
  }, [user?.id, mode]);

  useEffect(() => {
    if (isSubWindow) return;
    const refreshPrefs = (e: StorageEvent) => {
      if (e.key === PREFS_KEY) setPrefs(loadControllerPrefs());
    };
    window.addEventListener("storage", refreshPrefs);
    return () => window.removeEventListener("storage", refreshPrefs);
  }, [streamDeviceId]);

  const handlePrefsChange = (next: ControllerPreferences) => {
    setPrefs(next);
    saveControllerPrefs(next);
  };

  const handleHostConfigChange = async (next: LocalHostConfig) => {
    setHostConfig(next);
    saveLocalHostFallback(next);
    await invokeTauri("update_host_config", { config: next });
    if (user && mode === "desktop") {
      const fallbackName = navigator.userAgent.includes("Mac") ? "Mac" : "Desktop";
      const devInfo = await invokeTauri<{ hostname: string; os: string }>("get_device_info");
      const localName = devInfo?.hostname || fallbackName;
      if (next.allow_remote_control) {
        void invokeTauri("start_host_agent", {
          token: getStoredToken(),
          deviceId: localDeviceId,
          deviceName: localName,
          serverUrl: getServerBaseUrl(),
        });
      } else {
        void invokeTauri("stop_host_agent");
      }
      await updateDevice(localDeviceId, {
        allow_remote_control: next.allow_remote_control,
      }).catch(() => {});
      await refreshDevices();
    }
  };

  const handleLogout = () => {
    void invokeTauri("stop_host_agent");
    setStoredToken("");
    setUser(null);
    setDevices([]);
    setActiveStreamDevice(null);
    setActiveToolTarget(null);
  };

  useEffect(() => {
    const onUnauthorized = () => {
      handleLogout();
    };
    window.addEventListener("xdesk:unauthorized", onUnauthorized);
    return () => window.removeEventListener("xdesk:unauthorized", onUnauthorized);
  }, []);

  const handleConnectDevice = (d: Device) => {
    if (mode === "desktop") {
      const localIsMac = /mac/i.test(navigator.userAgent);
      const remoteIsMac = /mac|darwin/i.test(d.os || "");
      const cmdCtrlSwap =
        prefs.cmdCtrlSwap === "on"
          ? true
          : prefs.cmdCtrlSwap === "off"
            ? false
            : localIsMac !== remoteIsMac;
      void invokeTauri<boolean>("open_native_viewer", {
        deviceId: d.id,
        deviceName: d.name,
        token: getStoredToken(),
        serverUrl: getServerBaseUrl(),
        quality: prefs.quality,
        fpsCap: prefs.fpsCap,
        audioEnabled: prefs.defaultAudioOn,
        clipboardEnabled: prefs.desktopClipboardMode !== "off",
        abrEnabled: prefs.abrEnabled,
        cmdCtrlSwap,
        chroma444: prefs.chroma === "444",
        codec: prefs.codec,
        smartMouseMode: prefs.smartMouseMode,
        transportMode: prefs.transportMode,
        theme,
      }).then((nativeOk) => {
        if (nativeOk === true) return;
        void invokeTauri<boolean>("open_stream_window", { deviceId: d.id, deviceName: d.name }).then(
          (ok) => {
            if (ok !== true) setActiveStreamDevice(d);
          },
        );
      });
      return;
    }
    const url = `${window.location.origin}/?stream=${encodeURIComponent(d.id)}`;
    const win = window.open(url, "_blank");
    if (!win) {
      setActiveStreamDevice(d);
    }
  };

  const handleOpenTool = (d: Device, tool: HeadlessMode) => {
    if (mode === "desktop") {
      void invokeTauri<boolean>("open_tool_window", {
        deviceId: d.id,
        deviceName: d.name,
        toolMode: tool,
      }).then((ok) => {
        if (ok !== true) setActiveToolTarget({ device: d, tool });
      });
      return;
    }
    const url = `${window.location.origin}/?${tool}=${encodeURIComponent(d.id)}`;
    const win = window.open(url, "_blank");
    if (!win) {
      setActiveToolTarget({ device: d, tool });
    }
  };

  if (!authReady) {
    return (
      <div className="min-h-screen flex items-center justify-center bg-light-background dark:bg-dark-background text-[13px] text-light-muted-text dark:text-dark-muted-text">
        {tr("startingXdesk")}
      </div>
    );
  }

  if (!user) {
    return (
      <LoginPage
        mode={mode}
        health={health}
        theme={theme}
        onThemeChange={setTheme}
        onServerUrlChange={() => void refreshHealth()}
        onSuccess={(u) => setUser(u)}
      />
    );
  }

  const resolvedToolTarget = activeToolTarget ?? (toolWindowTarget
    ? {
        device:
          devices.find((d) => d.id === toolWindowTarget.deviceId) ?? {
            id: toolWindowTarget.deviceId,
            name: toolWindowTarget.deviceId,
            os: "",
          },
        tool: toolWindowTarget.tool,
      }
    : null);

  if (resolvedToolTarget) {
    return (
      <HeadlessPage
        key={resolvedToolTarget.device.id}
        mode={mode}
        device={resolvedToolTarget.device}
        initialTool={resolvedToolTarget.tool}
        openDesktop={mode==="desktop" ? ()=>{
          const target=devices.find(d=>d.id===resolvedToolTarget.device.id);
          if(target) handleConnectDevice(target);
          else void invokeTauri("open_stream_window",{deviceId:resolvedToolTarget.device.id,deviceName:resolvedToolTarget.device.name});
        }:undefined}
        onClose={() => {
          if (toolWindowTarget) {
            if (mode === "desktop") {
              void invokeTauri("close_current_window");
            } else {
              window.close();
            }
            return;
          }
          setActiveToolTarget(null);
        }}
      />
    );
  }

  const streamTarget = activeStreamDevice ?? (streamDeviceId
    ? devices.find((d) => d.id === streamDeviceId) ?? { id: streamDeviceId, name: streamDeviceId, os: "" }
    : null);

  if (streamTarget) {
    return (
      <StreamPage
        mode={mode}
        device={streamTarget}
        iceServers={iceServers}
        prefs={prefs}
        onPrefsChange={handlePrefsChange}
        onDisconnect={() => {
          if (streamDeviceId) {
            if (window.parent !== window) {
              window.parent.postMessage("xdesk.stream.closed", location.origin);
              return;
            }
            if (mode === "desktop") {
              void invokeTauri("close_current_window");
            } else {
              window.close();
            }
            return;
          }
          setActiveStreamDevice(null);
        }}
      />
    );
  }

  return (
    <AppShell
      mode={mode}
      activeTab={activeTab}
      onTabChange={setActiveTab}
      theme={theme}
      onThemeChange={setTheme}
      devices={devices}
      localDeviceId={localDeviceId}
      onOpenTool={handleOpenTool} onConnectDevice={handleConnectDevice}
      health={health}
      hostRunning={hostRunning}
    >
      <div key={activeTab} className="animate-page-enter">
        {activeTab === "devices" && (
          <DevicesPage
            mode={mode}
            devices={devices}
            localDeviceId={localDeviceId}
            serverVersion={health?.version}
            onRefresh={refreshDevices}
            onConnect={handleConnectDevice}
            onOpenTool={handleOpenTool}
          />
        )}
        {activeTab === "stream-input" && (
          <StreamInputPage mode={mode} prefs={prefs} onChange={handlePrefsChange} />
        )}
        {activeTab === "local-host" && mode === "desktop" && (
          <LocalHostPage hostRunning={hostRunning} config={hostConfig} onChange={handleHostConfigChange} />
        )}
        {activeTab === "audit" && <AuditLogsPage />}
        {activeTab === "account" && (
          <AccountPage
            user={user}
            serverVersion={health?.version}
            onIceConfigUpdated={() => {
              void fetchICE()
                .then((res) => {
                  if (res.ice_servers?.length) setIceServers(res.ice_servers);
                })
                .catch(() => {});
            }}
            onLogout={handleLogout}
          />
        )}
      </div>
    </AppShell>
  );
}
