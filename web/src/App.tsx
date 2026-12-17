import { useEffect, useRef, useState } from "react";
import { AppShell, NavTab } from "./components/AppShell";
import {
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
import { BrowserDemoHost } from "./lib/demoHost";
import { getClientMode, getServerBaseUrl, invokeTauri } from "./lib/platform";
import {
  ControllerPreferences,
  loadControllerPrefs,
  loadLocalHostFallback,
  LocalHostConfig,
  saveControllerPrefs,
  saveLocalHostFallback,
} from "./lib/prefs";
import { applyTheme, getSavedTheme, ThemeMode } from "./lib/theme";
import { AccountPage } from "./pages/AccountPage";
import { DevicesPage } from "./pages/DevicesPage";
import { LocalHostPage } from "./pages/LocalHostPage";
import { LoginPage } from "./pages/LoginPage";
import { StreamInputPage } from "./pages/StreamInputPage";
import { StreamPage } from "./pages/StreamPage";

export function App() {
  const mode = getClientMode();
  const [streamDeviceId] = useState<string | null>(() => {
    if (typeof window === "undefined") return null;
    const fromQuery = new URLSearchParams(window.location.search).get("stream");
    if (fromQuery) return fromQuery;
    const injected = (window as unknown as { __XDESK_STREAM_DEVICE_ID__?: string })
      .__XDESK_STREAM_DEVICE_ID__;
    return injected && injected.trim() ? injected.trim() : null;
  });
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
  const [activeStreamDevice, setActiveStreamDevice] = useState<Device | null>(null);
  const [demoHostActive, setDemoHostActive] = useState(false);

  const localDeviceId = getOrCreateLocalDeviceId();
  const demoHostRef = useRef<BrowserDemoHost | null>(null);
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
    const loadHealthAndAuth = async () => {
      await refreshHealth();

      const tauriCfg = await invokeTauri<LocalHostConfig>("get_host_config");
      if (tauriCfg) {
        setHostConfig(tauriCfg);
      }

      if (getStoredToken()) {
        try {
          const me = await fetchMe();
          setUser(me.user);
          const iceRes = await fetchICE().catch(() => null);
          if (iceRes?.ice_servers?.length) {
            setIceServers(iceRes.ice_servers);
          }
        } catch {
          setStoredToken("");
        }
      }
      setAuthReady(true);
    };
    void loadHealthAndAuth();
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
    if (mode === "desktop" && !streamDeviceId) {
      void (async () => {
        const fallbackName = navigator.userAgent.includes("Mac") ? "Mac" : "Desktop";
        const devInfo = await invokeTauri<{ hostname: string }>("get_device_info");
        const localName = devInfo?.hostname || fallbackName;
        await registerDevice({
          id: localDeviceId,
          name: localName,
          os: navigator.userAgent.includes("Mac") ? "macOS" : "Windows",
          gpu: navigator.userAgent.includes("Mac") ? "VideoToolbox" : "Hardware NVENC/AMF",
          resolution: `${window.screen.width}x${window.screen.height}`,
          refresh_rate: 60,
          codecs: "H.264",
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
      } else if (msg.type === "device.status") {
        void refreshDevices();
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
    if (!streamDeviceId) {
      window.addEventListener("focus", refreshAll);
      document.addEventListener("visibilitychange", onVisibility);
      pollTimer = window.setInterval(() => {
        if (document.visibilityState === "visible") {
          refreshAll();
        }
      }, 15_000);
    }

    return () => {
      if (!streamDeviceId) {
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
      const devInfo = await invokeTauri<{ hostname: string }>("get_device_info");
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

  const handleToggleDemoHost = async () => {
    if (demoHostActive) {
      demoHostRef.current?.stop();
      demoHostRef.current = null;
      setDemoHostActive(false);
      await refreshDevices();
      return;
    }
    try {
      const host = new BrowserDemoHost();
      demoHostRef.current = host;
      await host.start(
        "demo_" + localDeviceId,
        iceServers,
        () => {
          setDemoHostActive(false);
          void refreshDevices();
        },
      );
      setDemoHostActive(true);
      await refreshDevices();
    } catch {
      demoHostRef.current = null;
      setDemoHostActive(false);
    }
  };

  const handleLogout = () => {
    demoHostRef.current?.stop();
    setDemoHostActive(false);
    void invokeTauri("stop_host_agent");
    setStoredToken("");
    setUser(null);
    setDevices([]);
    setActiveStreamDevice(null);
  };

  const handleConnectDevice = (d: Device) => {
    if (mode === "desktop") {
      void invokeTauri<boolean>("open_native_viewer", {
        deviceId: d.id,
        deviceName: d.name,
        token: getStoredToken(),
        serverUrl: getServerBaseUrl(),
        quality: prefs.quality,
        fpsCap: prefs.fpsCap,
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

  if (!authReady) {
    return (
      <div className="min-h-screen flex items-center justify-center bg-light-background dark:bg-dark-background text-[13px] text-light-muted-text dark:text-dark-muted-text">
        正在初始化 XDesk...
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

  const streamTarget: Device | null = activeStreamDevice
    ? activeStreamDevice
    : streamDeviceId
      ? devices.find((d) => d.id === streamDeviceId) || {
          id: streamDeviceId,
          user_id: user.id,
          name: "远程主机",
          os: "",
          gpu: "",
          resolution: "1920x1080",
          refresh_rate: 60,
          codecs: "H.264",
          allow_remote_control: true,
          mac_address: "",
          online: true,
          last_seen_at: 0,
        }
      : null;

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
      onConnectDevice={handleConnectDevice}
      health={health}
      hostRunning={hostConfig.allow_remote_control}
    >
      {activeTab === "devices" && (
        <DevicesPage
          mode={mode}
          devices={devices}
          localDeviceId={localDeviceId}
          onRefresh={refreshDevices}
          onConnect={handleConnectDevice}
          demoHostActive={demoHostActive}
          onToggleDemoHost={handleToggleDemoHost}
        />
      )}
      {activeTab === "stream-input" && (
        <StreamInputPage mode={mode} prefs={prefs} onChange={handlePrefsChange} />
      )}
      {activeTab === "local-host" && mode === "desktop" && (
        <LocalHostPage config={hostConfig} onChange={handleHostConfigChange} />
      )}
      {activeTab === "account" && <AccountPage user={user} onLogout={handleLogout} />}
    </AppShell>
  );
}
