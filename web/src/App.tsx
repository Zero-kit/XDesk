import { UpdatePolicyContext, useUpdatePolicies } from "./hooks/useUpdatePolicies";
import { useRemoteDesktopUpdate } from "./hooks/useRemoteDesktopUpdate";
import { devicePreferencesEvent, preferencesForDevice, updateDevicePreference } from "./lib/devicePreferences";
import { accountPreferenceFields, accountScope, accountSyncActive, accountSyncError, accountSyncLoaded,
  openAccountSync, refreshAccountSync, subscribeAccountSync, updateAccountSync } from "./lib/accountSync";
import { openToolWindow, toolWindowTarget as readToolTarget, type HeadlessMode } from "./lib/toolWindow";
import { tr, locale, subscribeLanguage, languageSnapshot, setLanguage, restoreLocalLanguage } from "./i18n/index.ts";
import { lazy, Suspense, useSyncExternalStore, useEffect, useLayoutEffect, useRef, useState } from "react";
import { AppShell, NavTab } from "./components/AppShell";
import {
  ApiError,
  accountSyncAPI,
  Device,
  fetchDevices,
  fetchHealth,
  fetchICE,
  fetchMe,
  getOrCreateLocalDeviceId,
  getStoredToken,
  HealthInfo,
  loadDesktopDeviceIdentity,
  type LocalDeviceIdentity,
  registerDevice,
  setStoredToken,
  SignalingSocket,
  updateDevice,
  User,
} from "./lib/api";
import { shouldSwapCmdCtrl } from "./lib/deviceOs";
import { getDesktopInfo, isApplePlatform, getClientMode, getServerBaseUrl, invokeTauri, localPlatform } from "./lib/platform";
import type { MacPermissions } from "./components/host/MacPermissionsCard";
import {
  ControllerPreferences,
  type DeviceStreamPreferences,
  loadControllerPrefs,
  loadLocalHostFallback,
  LocalHostConfig,
  saveControllerPrefs,
  LOCAL_CONTROLLER_KEY,
  saveLocalHostFallback,
} from "./lib/prefs";
import { applyTheme, getSavedTheme, ThemeMode } from "./lib/theme";
import { APP_VERSION, FALLBACK_STUN_URL } from "./lib/product";
import { AccountPage } from "./pages/AccountPage";
import { AuditLogsPage } from "./pages/AuditLogsPage";
import { DevicesPage } from "./pages/DevicesPage";
import { openDisplayWindow, streamDeviceId as readStreamDeviceId } from "./lib/displayWindows";
import { LocalHostPage } from "./pages/LocalHostPage";
import { OnboardingPage, completeOnboarding, needsOnboarding } from "./pages/OnboardingPage";
import { LoginPage } from "./pages/LoginPage";
import { StreamInputPage } from "./pages/StreamInputPage";
import { watchForwardTemplates } from "./lib/portForward";

const StreamPage = lazy(() => import("./pages/StreamPage").then(m => ({ default: m.StreamPage })));
const HeadlessPage = lazy(() => import("./pages/HeadlessPage").then(m => ({ default: m.HeadlessPage })));

function WindowLoading({ dark }: { dark: boolean }) {
  return (
    <div role="status" className={`min-h-screen grid place-items-center text-xs ${dark
      ? "bg-zinc-950 text-zinc-400"
      : "bg-light-background text-light-muted-text dark:bg-dark-background dark:text-dark-muted-text"}`}>
      {tr("connecting")}
    </div>
  );
}

async function localIdentity() {
  const info = await getDesktopInfo();
  return { name: info?.hostname || (isApplePlatform() ? "Mac" : "Desktop"), os: info?.os };
}

function startHost(deviceId: string, deviceName: string) {
  void invokeTauri("start_host_agent", {
    token: getStoredToken(), deviceId, deviceName, serverUrl: getServerBaseUrl(),
  });
}

export function App() {
  useSyncExternalStore(subscribeLanguage, languageSnapshot);
  const mode = getClientMode();
  const language = locale();
  const [streamDeviceId] = useState(readStreamDeviceId);
  const [toolWindowTarget] = useState(readToolTarget);
  const isSubWindow = Boolean(streamDeviceId || toolWindowTarget);
  useEffect(() => {
    if (mode === "desktop" && !isSubWindow) void invokeTauri("set_language", { language });
  }, [mode, isSubWindow, language]);
  const [theme, setTheme] = useState<ThemeMode>(() => getSavedTheme());
  const [health, setHealth] = useState<HealthInfo | null>(null);
  const [user, setUser] = useState<User | null>(null);
  const [authReady, setAuthReady] = useState(false);
  const syncServer = user ? getServerBaseUrl() : "";
  const userID = user?.id;
  const preferenceScope = userID ? accountScope(syncServer, userID) : "";
  const forwardLifecycle = useRef<Promise<unknown>>(Promise.resolve());
  useEffect(() => {
    if (mode !== "desktop" || isSubWindow || !authReady) return;
    const credentials = userID && { server: syncServer, userId: userID, token: getStoredToken() };
    forwardLifecycle.current = forwardLifecycle.current.then(() => credentials
      ? invokeTauri("start_port_forward", credentials)
      : invokeTauri("stop_port_forward"));
    if (credentials) return watchForwardTemplates(preferenceScope, forwardLifecycle.current);
  }, [mode, isSubWindow, authReady, userID, syncServer, preferenceScope]);
  const [activeTab, setActiveTab] = useState<NavTab>("devices");
  const [initialGuide, setInitialGuide] = useState(false);
  const [syncReady, setSyncReady] = useState(false);
  const [syncError, setSyncError] = useState("");
  useEffect(() => {
    if (mode !== "desktop" || isSubWindow || !authReady || !user || !syncReady || !needsOnboarding()) return;
    setInitialGuide(true);
    setActiveTab("guide");
  }, [mode, isSubWindow, authReady, syncReady, user?.id]);
  const [devices, setDevices] = useState<Device[]>([]);
  const [deviceListStatus, setDeviceListStatus] = useState<"loading" | "ready" | "error">("loading");
  const deviceRequest = useRef(0);
  const [iceServers, setIceServers] = useState<RTCIceServer[]>([
    { urls: FALLBACK_STUN_URL },
  ]);
  const [prefs, setPrefs] = useState<ControllerPreferences>(() => loadControllerPrefs());
  useLayoutEffect(() => {
    if (!userID) return;
    const update = () => {
      setPrefs(loadControllerPrefs());
      setSyncReady(accountSyncLoaded());
      setSyncError(accountSyncError());
      const cloud = accountPreferenceFields();
      setTheme(cloud.theme === "light" || cloud.theme === "dark" ? cloud.theme : "system");
      const nextLanguage = cloud.language === "zh" ? "zh-CN" : cloud.language === "en" ? "en-US" : "system";
      setLanguage(nextLanguage, false);
      window.dispatchEvent(new Event(devicePreferencesEvent));
    };
    const unsubscribe = subscribeAccountSync(update);
    const close = openAccountSync(syncServer, userID, accountSyncAPI(syncServer, getStoredToken()));
    return () => {
      unsubscribe();
      close();
      restoreLocalLanguage();
    };
  }, [userID, syncServer]);
  const [hostConfig, setHostConfig] = useState<LocalHostConfig>(() => loadLocalHostFallback());
  useEffect(() => { saveLocalHostFallback(hostConfig); }, [hostConfig]);
  const [hostServiceDraft, setHostServiceDraft] = useState<Partial<LocalHostConfig>>({});
  const [hostServiceBusy, setHostServiceBusy] = useState(false);
  const [hostRunning, setHostRunning] = useState<boolean | null>(null);
  const [hostNeedsSetup, setHostNeedsSetup] = useState(false);
  useEffect(() => {
    if (mode !== "desktop" || isSubWindow || !user) return;
    let cancelled = false;
    let busy = false;
    const check = async () => {
      if (busy || document.hidden) return;
      busy = true;
      const platform = localPlatform();
      const [running, missingSetup] = await Promise.all([
        invokeTauri<boolean>("host_agent_running"),
        !hostConfig.allow_remote_control ? false
          : platform === "windows"
            ? invokeTauri<{ installed: boolean; running: boolean }>("get_windows_service_status")
              .then(service => Boolean(service && (!service.installed || !service.running)))
            : platform === "macos"
              ? invokeTauri<MacPermissions>("get_macos_permissions")
                .then(permissions => Boolean(permissions?.supported && (!permissions.screen_recording || !permissions.accessibility)))
              : false,
      ]);
      if (!cancelled) {
        setHostRunning(running);
        setHostNeedsSetup(missingSetup);
      }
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

  const [activeStreamDevice, setActiveStreamDevice] = useState<(Pick<Device, "id" | "name" | "os"> & { viewOnly?: boolean }) | null>(null);
  const [activeToolTarget, setActiveToolTarget] = useState<{ device: Pick<Device, "id" | "name" | "os">; tool: HeadlessMode; returnToStream?: boolean } | null>(null);
  useEffect(() => {
    if (mode !== "desktop" || isSubWindow) return;
    let disposed = false;
    const listeners: Array<() => void> = [];
    const track = (stop: () => void) => { if (disposed) stop(); else listeners.push(stop); };
    const syncNotice = async () => {
      const config = await invokeTauri<LocalHostConfig>("get_host_config");
      if (!disposed && config) setHostConfig(current => current.show_host_sessions === config.show_host_sessions
        ? current : { ...current, show_host_sessions: config.show_host_sessions });
    };
    window.addEventListener("focus", syncNotice);
    void import("@tauri-apps/api/event").then(({ listen }) => Promise.allSettled([
      listen<{ id: string; scope?: string; stream: Partial<DeviceStreamPreferences> }>("xdesk-viewer-preferences", ({ payload }) => {
        if (!disposed && preferenceScope && payload.scope === preferenceScope) updateDevicePreference(payload.id, { stream: payload.stream });
      }).then(track),
      listen<{ id: string; name: string; returnToStream?: boolean }>("xdesk-open-workspace", ({ payload }) => {
        if (!disposed) setActiveToolTarget({
          device: { id: payload.id, name: payload.name, os: "" },
          tool: "workspace",
          returnToStream: payload.returnToStream,
        });
      }).then(track),
      listen("xdesk-close-workspace", () => {
        if (!disposed) setActiveToolTarget(target => target?.tool === "workspace" ? null : target);
      }).then(track),
      listen<boolean>("xdesk-host-session-notice", ({ payload }) => {
        if (!disposed) setHostConfig(current => ({ ...current, show_host_sessions: payload }));
      }).then(track),
    ])).catch(() => {});
    return () => { disposed = true; window.removeEventListener("focus", syncNotice); listeners.forEach(stop => stop()); };
  }, [mode, isSubWindow, preferenceScope]);
  const [registeredIdentity, setDesktopIdentity] = useState<{ scope: string; identity: LocalDeviceIdentity }>();
  const desktopIdentity = registeredIdentity?.scope === preferenceScope ? registeredIdentity.identity : undefined;
  const [desktopIdentityError, setDesktopIdentityError] = useState("");
  useEffect(() => {
    if (mode !== "desktop" || isSubWindow || !preferenceScope) return;
    let active = true;
    setDesktopIdentityError("");
    void loadDesktopDeviceIdentity(preferenceScope).then(identity => {
      if (active) setDesktopIdentity({ scope: preferenceScope, identity });
    }).catch(error => {
      if (active) setDesktopIdentityError(error instanceof Error ? error.message : String(error));
    });
    return () => { active = false; };
  }, [mode, isSubWindow, preferenceScope]);
  const localDeviceId = mode === "desktop" ? desktopIdentity?.id ?? "" : getOrCreateLocalDeviceId(preferenceScope);
  const updatePolicies = useUpdatePolicies(user?.id, desktopIdentity, desktopIdentityError);
  useRemoteDesktopUpdate(updatePolicies.local, updatePolicies.channel, mode === "desktop" && !isSubWindow && Boolean(user));
  const ctrlSocketRef = useRef<SignalingSocket | null>(null);

  useEffect(() => {
    applyTheme(theme, !accountSyncActive());
    if (mode === "desktop" && !isSubWindow) void invokeTauri("set_viewer_theme", { theme });
    if (theme !== "system") return;
    const preference = window.matchMedia?.("(prefers-color-scheme: dark)");
    const onChange = () => applyTheme(theme, !accountSyncActive());
    preference?.addEventListener?.("change", onChange);
    return () => preference?.removeEventListener?.("change", onChange);
  }, [theme, mode, isSubWindow]);

  const refreshIce = () => {
    void fetchICE().then(({ ice_servers }) => {
      if (ice_servers?.length) setIceServers(ice_servers);
    }).catch(() => {});
  };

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
    const request = ++deviceRequest.current;
    setDeviceListStatus(status => status === "error" ? "loading" : status);
    try {
      const res = await fetchDevices();
      if (request !== deviceRequest.current) return;
      setDevices(res.devices);
      setDeviceListStatus("ready");
    } catch {
      if (request === deviceRequest.current) setDeviceListStatus("error");
    }
  };

  useEffect(() => {
    if (!user) return;
    let active = true;
    const token = getStoredToken();
    const currentAccount = () => active && getStoredToken() === token && getServerBaseUrl() === syncServer;
    void refreshDevices();
    refreshIce();

    // Desktop main window auto-registers this machine and starts the managed background xdesk-host sidecar.
    // Secondary ?stream=... windows skip host registration so they don't spawn a competing host agent.
    if (mode === "desktop" && !isSubWindow && localDeviceId) {
      void (async () => {
        const { name: localName, os } = await localIdentity();
        if (!currentAccount()) return;
        try {
          await registerDevice({
            id: localDeviceId,
            name: localName,
            os,
            version: APP_VERSION,
            allow_remote_control: hostConfig.allow_remote_control,
          });
        } catch (error) {
          if (!(error instanceof ApiError) || error.status !== 403 || error.code !== "device_owned_by_another_account" || !currentAccount()) throw error;
          const identity = await loadDesktopDeviceIdentity(preferenceScope, true);
          if (identity.id === localDeviceId) throw error;
          if (currentAccount()) setDesktopIdentity({ scope: preferenceScope, identity });
          return;
        }
        if (!currentAccount()) return;
        await refreshDevices();
        if (!currentAccount()) return;
        void updatePolicies.refresh();

        if (hostConfig.allow_remote_control) {
          startHost(localDeviceId, localName);
        }
      })().catch(error => {
        if (currentAccount()) setDesktopIdentityError(error instanceof Error ? error.message : String(error));
      });
    }

    const sock = new SignalingSocket("controller");
    ctrlSocketRef.current = sock;
    sock.onMessage((msg) => {
      if (msg.type === "ws.ready") {
        refreshAccountSync();
        void updatePolicies.refresh();
        void refreshDevices();
        void refreshHealth();
        refreshIce();
      } else if (msg.type === "account.sync") {
        refreshAccountSync(msg.sync_rev);
        if (msg.scope === "all") void refreshDevices();
      } else if (msg.type === "device.update_policy") {
        void updatePolicies.refresh();
        window.dispatchEvent(new Event("xdesk:update-task"));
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
      refreshAccountSync();
      void updatePolicies.refresh();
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
      active = false;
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
  }, [user?.id, mode, localDeviceId, preferenceScope, syncServer, updatePolicies.refresh]);

  useEffect(() => {
    if (isSubWindow) return;
    const refreshPrefs = (e: StorageEvent) => {
      if (e.key === LOCAL_CONTROLLER_KEY) setPrefs(loadControllerPrefs());
    };
    window.addEventListener("storage", refreshPrefs);
    return () => window.removeEventListener("storage", refreshPrefs);
  }, [streamDeviceId]);

  const handlePrefsChange = (next: ControllerPreferences) => {
    saveControllerPrefs(prefs, next);
    setPrefs(loadControllerPrefs());
  };

  const handleHostConfigChange = async (next: LocalHostConfig) => {
    setHostConfig(current => ({
      ...next,
      port_forward: current.port_forward,
      port_forward_revision: current.port_forward_revision,
    }));
    await invokeTauri("update_host_config", { config: next });
    if (user && mode === "desktop" && localDeviceId) {
      if (next.allow_remote_control) {
        const { name } = await localIdentity();
        startHost(localDeviceId, name);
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
    setInitialGuide(false);
    setActiveTab("devices");
    setSyncReady(false);
    setSyncError("");
    setTheme(getSavedTheme());
    ++deviceRequest.current;
    setDevices([]);
    setDeviceListStatus("loading");
    setActiveStreamDevice(null);
    setActiveToolTarget(null);
    setHostServiceDraft({});
  };

  useEffect(() => {
    const onUnauthorized = () => {
      handleLogout();
    };
    window.addEventListener("xdesk:unauthorized", onUnauthorized);
    return () => window.removeEventListener("xdesk:unauthorized", onUnauthorized);
  }, []);

  const handleConnectDevice = (d: Pick<Device, "id" | "name" | "os">, viewOnly = false) => {
    updateDevicePreference(d.id, { connectedAt: Date.now() });
    const openStream = () => openDisplayWindow(mode, d, { viewOnly }).catch(() => setActiveStreamDevice({ ...d, viewOnly }));
    if (mode === "desktop") {
      const streamPrefs = preferencesForDevice(d.id, prefs);
      const cmdCtrlSwap = shouldSwapCmdCtrl(prefs.cmdCtrlSwap, isApplePlatform(), d.os);
      void invokeTauri<boolean>("open_native_viewer", {
        deviceId: d.id,
        accountScope: preferenceScope,
        deviceName: d.name,
        viewOnly,
        token: getStoredToken(),
        serverUrl: getServerBaseUrl(),
        quality: streamPrefs.quality,
        fpsCap: streamPrefs.fpsCap,
        audioEnabled: prefs.defaultAudioOn,
        clipboardEnabled: prefs.desktopClipboardMode !== "off",
        abrEnabled: prefs.abrEnabled,
        cmdCtrlSwap,
        chroma444: streamPrefs.chroma === "444",
        codec: prefs.codec === "av1" ? "auto" : prefs.codec,
        smartMouseMode: streamPrefs.smartMouseMode,
        transportMode: prefs.transportMode,
        theme,
      }).then((nativeOk) => {
        if (nativeOk !== true) void openStream();
      });
      return;
    }
    void openStream();
  };

  const closeWindow = () => {
    if (mode === "desktop") void invokeTauri("close_current_window");
    else window.close();
  };

  const handleOpenTool = (device: Device, tool: HeadlessMode) => {
    void openToolWindow(mode, device, tool).then((opened) => {
      if (!opened && tool !== "port_forward") setActiveToolTarget({ device, tool });
    });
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
    const target = devices.find(d => d.id === resolvedToolTarget.device.id) ?? resolvedToolTarget.device;
    const returnToStream = activeToolTarget?.returnToStream;
    const closeInlineTool = () => {
      if (returnToStream) void invokeTauri("return_from_workspace");
      setActiveToolTarget(null);
    };
    return (
      <Suspense fallback={<WindowLoading dark={resolvedToolTarget.tool === "terminal"} />}>
        <HeadlessPage
          key={resolvedToolTarget.device.id}
          mode={mode}
          device={target}
          inline={Boolean(activeToolTarget)}
          initialTool={resolvedToolTarget.tool}
          openDesktop={returnToStream ? closeInlineTool : mode === "desktop" ? () => handleConnectDevice(target) : undefined}
          returnToStream={returnToStream}
          onClose={toolWindowTarget ? closeWindow : closeInlineTool}
        />
      </Suspense>
    );
  }

  const streamTarget = activeStreamDevice ?? (streamDeviceId
    ? devices.find((d) => d.id === streamDeviceId) ?? { id: streamDeviceId, name: streamDeviceId, os: "" }
    : null);

  if (streamTarget) {
    return (
      <Suspense fallback={<WindowLoading dark />}>
        <StreamPage
          key={streamTarget.id}
          mode={mode}
          device={streamTarget}
          initialViewOnly={activeStreamDevice?.viewOnly}
          iceServers={iceServers}
          prefs={preferencesForDevice(streamTarget.id, prefs)}
          onDevicePrefsChange={stream => { updateDevicePreference(streamTarget.id, { stream }); }}
          onTransportPrefChange={transportMode => handlePrefsChange({ ...prefs, transportMode })}
          onDisconnect={() => {
            if (streamDeviceId) {
              if (window.parent !== window) {
                window.parent.postMessage("xdesk.stream.closed", location.origin);
                return;
              }
              closeWindow();
              return;
            }
            setActiveStreamDevice(null);
          }}
        />
      </Suspense>
    );
  }

  const closeInitialGuide = (tab: NavTab) => {
    if (initialGuide && tab !== "guide") {
      completeOnboarding();
      setInitialGuide(false);
    }
    setActiveTab(tab);
  };
  const hostSettings = mode === "desktop" && (
    <LocalHostPage
      hostRunning={hostRunning}
      config={hostConfig}
      onChange={handleHostConfigChange}
      onForwardApplied={next => setHostConfig(current => ({
        ...current,
        port_forward: next.port_forward,
        port_forward_revision: next.port_forward_revision,
      }))}
      draft={hostServiceDraft}
      setDraft={setHostServiceDraft}
      svcBusy={hostServiceBusy}
      setSvcBusy={setHostServiceBusy}
    />
  );
  return (
    <UpdatePolicyContext.Provider value={updatePolicies}>
      <AppShell
        mode={mode}
        activeTab={activeTab}
        onTabChange={closeInitialGuide}
        theme={theme}
        onThemeChange={next => updateAccountSync({ theme: next })}
        devices={devices}
        localDeviceId={localDeviceId}
        onOpenTool={handleOpenTool} onConnectDevice={handleConnectDevice}
        health={health}
        hostRunning={hostRunning}
        guideNeedsAttention={mode === "desktop" && hostConfig.allow_remote_control && (hostRunning === false || hostNeedsSetup)}
      >
        {syncError && <p role="alert" className="mb-3 rounded-md border border-error-border bg-error-surface px-3 py-2 text-xs text-error-text dark:border-hud-danger/30 dark:bg-hud-danger-bg dark:text-hud-danger">{tr("operationFailed", syncError)}</p>}
        <div key={activeTab} className="animate-page-enter">
          {activeTab === "devices" && (
            <DevicesPage
              mode={mode}
              devices={devices}
              loading={deviceListStatus === "loading"}
              loadFailed={deviceListStatus === "error"}
              localDeviceId={localDeviceId}
              serverVersion={health?.version}
              onRefresh={refreshDevices}
              onConnect={handleConnectDevice}
              onOpenTool={handleOpenTool}
              onOpenHostSettings={() => closeInitialGuide("local-host")}
            />
          )}
          {activeTab === "stream-input" && (
            <StreamInputPage mode={mode} prefs={prefs} onChange={handlePrefsChange} />
          )}
          {activeTab === "local-host" && hostSettings}
          {activeTab === "guide" && (
            <OnboardingPage mode={mode} health={health} onRefreshHealth={refreshHealth}
              firstRun={initialGuide} onNavigate={closeInitialGuide}
              hostAllowed={hostConfig.allow_remote_control}
              onHostAllowed={allowed => handleHostConfigChange({ ...hostConfig, allow_remote_control: allowed })} />
          )}
          {activeTab === "audit" && <AuditLogsPage />}
          {activeTab === "account" && (
            <AccountPage
              user={user}
              serverVersion={health?.version}
              onIceConfigUpdated={refreshIce}
              onLogout={handleLogout}
            />
          )}
        </div>
      </AppShell>
    </UpdatePolicyContext.Provider>
  );
}
