import { Pairing, type PairingTarget } from "./components/devices/Pairing";
import { controllerKey } from "./lib/pairing";
import { hdrCompatible } from "./lib/videoNegotiation";
import { hostStatus, type WinServiceStatus } from "./lib/hostStatus";
import { useDeviceList } from "./hooks/useDeviceList";
import { useHostSettings } from "./hooks/useHostSettings";
import { useSessionStartup } from "./hooks/useSessionStartup";
import { UpdatePolicyContext, useUpdatePolicies } from "./hooks/useUpdatePolicies";
import { useRemoteDesktopUpdate } from "./hooks/useRemoteDesktopUpdate";
import { devicePreferencesEvent, preferencesForDevice, updateDevicePreference } from "./lib/devicePreferences";
import { accountPreferenceFields, accountScope, accountSyncOwner, accountSyncActive, accountSyncError, accountSyncLoaded,
  openAccountSync, refreshAccountSync, subscribeAccountSync, updateAccountSync } from "./lib/accountSync";
import { openToolWindow, toolWindowTarget as readToolTarget, type HeadlessMode } from "./lib/toolWindow";
import { tr, locale, subscribeLanguage, languageSnapshot, setLanguage, restoreLocalLanguage } from "./i18n/index.ts";
import { lazy, useSyncExternalStore, useEffect, useLayoutEffect, useRef, useState } from "react";
import { completeOnboarding, needsOnboarding } from "./lib/onboarding";
import { PageBoundary } from "./components/PageBoundary";
import { AppShell, NavTab } from "./components/AppShell";
import {
  ApiError,
  accountSyncAPI,
  Device,
  fetchICE,
  fetchHostCredential,
  getOrCreateLocalDeviceId,
  getStoredToken,
  loadDesktopDeviceIdentity,
  type LocalDeviceIdentity,
  registerDevice,
  setStoredToken,
  revokeBrowserSession,
  SignalingSocket,
  updateDevice,
} from "./lib/api";
import { desktopPlatform, shouldSwapCmdCtrl } from "./lib/deviceOs";
import { getDesktopInfo, hasHDR10Viewer, isApplePlatform, getClientMode, getServerBaseUrl, invokeTauri, invokeTauriStrict, localPlatform } from "./lib/platform";
import type { MacPermissions } from "./components/host/MacPermissionsCard";
import {
  ControllerPreferences,
  type DeviceStreamPreferences,
  loadControllerPrefs,
  LocalHostConfig,
  saveControllerPrefs,
  LOCAL_CONTROLLER_KEY,
} from "./lib/prefs";
import { publishBadgeAppearance } from "./lib/badgeAppearance";
import { applyTheme, getSavedTheme, ThemeMode } from "./lib/theme";
import { APP_VERSION } from "./lib/product";
import { DevicesPage } from "./pages/DevicesPage";
import { openDisplayWindow, streamDeviceId as readStreamDeviceId } from "./lib/displayWindows";
import { LoginPage } from "./pages/LoginPage";
import { watchForwardTemplates } from "./lib/portForward";

const AccountPage = lazy(() => import("./pages/AccountPage").then(m => ({ default: m.AccountPage })));
const LocalHostPage = lazy(() => import("./pages/LocalHostPage").then(m => ({ default: m.LocalHostPage })));
const OnboardingPage = lazy(() => import("./pages/OnboardingPage").then(m => ({ default: m.OnboardingPage })));
const AuditLogsPage = lazy(() => import("./pages/AuditLogsPage").then(m => ({ default: m.AuditLogsPage })));
const StreamInputPage = lazy(() => import("./pages/StreamInputPage").then(m => ({ default: m.StreamInputPage })));
const StreamPage = lazy(() => import("./pages/StreamPage").then(m => ({ default: m.StreamPage })));
const HeadlessPage = lazy(() => import("./pages/HeadlessPage").then(m => ({ default: m.HeadlessPage })));

function WindowLoading({ dark }: { dark: boolean }) {
  return (
    <div role="status" className={`min-h-screen grid place-items-center text-xs ${dark
      ? "bg-stream-background text-hud-muted"
      : "bg-background text-muted-foreground  "}`}>
      {tr("connecting")}
    </div>
  );
}

async function localIdentity() {
  const info = await getDesktopInfo();
  return { name: info?.hostname || (isApplePlatform() ? "Mac" : "Desktop"), os: info?.os ? desktopPlatform(info) : undefined };
}

async function startHost(deviceId: string, deviceName: string, serviceSync?: "restore" | "login") {
  const serverUrl = getServerBaseUrl();
  const session = getStoredToken();
  const { token } = await fetchHostCredential(deviceId);
  if (!token?.startsWith("xdh1.") || serverUrl !== getServerBaseUrl() || !session || session !== getStoredToken()) {
    throw new Error(tr("serviceLoginRequired"));
  }
  const started = await invokeTauriStrict<boolean>("start_host_agent", {
    token, deviceId, deviceName, serverUrl, serviceSync,
  });
  return started ? token : null;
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
  useEffect(() => {
    if (mode === "desktop" && !isSubWindow) return publishBadgeAppearance(theme, language);
  }, [mode, isSubWindow, theme, language]);
  const hostSettingsStore = useHostSettings();
  const { config: hostConfig, setConfig: setHostConfig } = hostSettingsStore;
  const { health, checkingHealth, refreshHealth, acceptServerHealth, cancelRestore, authReady, user, setUser } = useSessionStartup(setHostConfig);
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
  const [aboutRequest, setAboutRequest] = useState(0);
  const [initialGuide, setInitialGuide] = useState(false);
  const [syncReady, setSyncReady] = useState(false);
  const [syncError, setSyncError] = useState("");
  const [protocolMismatch, setProtocolMismatch] = useState(false);
  useEffect(() => {
    if (mode !== "desktop" || isSubWindow || !authReady || !user || !syncReady || !needsOnboarding()) return;
    setInitialGuide(true);
    setActiveTab("guide");
  }, [mode, isSubWindow, authReady, syncReady, user?.id]);
  const { devices, deviceListStatus, refreshDevices, hidePreview, resetDevices } = useDeviceList();
  const [iceServers, setIceServers] = useState<RTCIceServer[]>([]);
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
  const [hostServiceDraft, setHostServiceDraft] = useState<Partial<LocalHostConfig>>({});
  const [hostServiceBusy, setHostServiceBusy] = useState(false);
  const [hostRunning, setHostRunning] = useState<boolean | null>(null);
  const [winSvc, setWinSvc] = useState<WinServiceStatus | null>(null);
  const [serviceSyncFailed, setServiceSyncFailed] = useState(false);
  const interactiveLogin = useRef(false);
  const [hostNeedsSetup, setHostNeedsSetup] = useState(false);
  useEffect(() => {
    if (mode !== "desktop" || isSubWindow || !user || hostServiceBusy) return;
    let cancelled = false;
    let busy = false;
    const check = async () => {
      if (busy || document.hidden) return;
      busy = true;
      const platform = localPlatform();
      const service = platform === "windows" ? await invokeTauri<WinServiceStatus>("get_windows_service_status") : null;
      const [running, missingSetup] = await Promise.all([
        service?.running || invokeTauri<boolean>("host_agent_running"),
        hostConfig.allow_remote_control && platform === "macos"
          ? invokeTauri<MacPermissions>("get_macos_permissions")
            .then(permissions => Boolean(permissions?.supported && (!permissions.screen_recording || !permissions.accessibility)))
          : Boolean(service && !service.running),
      ]);
      if (!cancelled) {
        setHostRunning(running);
        setWinSvc(prev => prev?.running === service?.running && prev?.installed === service?.installed ? prev : service);
        setHostNeedsSetup(missingSetup);
      }
      busy = false;
    };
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
  }, [mode, isSubWindow, user, hostConfig.allow_remote_control, hostServiceBusy]);

  const [assistanceCode, setAssistanceCode] = useState<string>();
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
    const token = getStoredToken();
    const stillCurrent = () => active && token === getStoredToken() && syncServer === getServerBaseUrl();
    setDesktopIdentityError("");
    void loadDesktopDeviceIdentity(preferenceScope).then(identity => {
      if (stillCurrent()) setDesktopIdentity({ scope: preferenceScope, identity });
    }).catch(error => {
      if (stillCurrent()) setDesktopIdentityError(error instanceof Error ? error.message : String(error));
    });
    return () => { active = false; };
  }, [mode, isSubWindow, preferenceScope, syncServer]);
  const localDeviceId = mode === "desktop" ? desktopIdentity?.id ?? "" : getOrCreateLocalDeviceId(preferenceScope);
  const localOnline = localDeviceId && deviceListStatus === "ready" ? devices.find(d => d.id === localDeviceId)?.online ?? null : null;
  const hostState = hostStatus(hostConfig.allow_remote_control, hostRunning, localOnline);
  useEffect(() => {
    if (hostState === "online" || winSvc?.installed === false) setServiceSyncFailed(false);
  }, [hostState, winSvc?.installed]);
  const updatePolicies = useUpdatePolicies(user?.id, desktopIdentity, desktopIdentityError);
  useRemoteDesktopUpdate(updatePolicies.local, updatePolicies.channel, mode === "desktop" && !isSubWindow && Boolean(user));

  useEffect(() => {
    applyTheme(theme, !accountSyncActive());
    if (mode === "desktop" && !isSubWindow) void invokeTauri("set_viewer_theme", { theme });
    if (theme !== "system") return;
    const preference = window.matchMedia?.("(prefers-color-scheme: dark)");
    const onChange = () => applyTheme(theme, !accountSyncActive());
    preference?.addEventListener?.("change", onChange);
    return () => preference?.removeEventListener?.("change", onChange);
  }, [theme, mode, isSubWindow]);

  const iceRequest = useRef(0);
  const refreshIce = () => {
    const request = ++iceRequest.current;
    void fetchICE().then(({ ice_servers }) => {
      if (request !== iceRequest.current) return;
      setIceServers(Array.isArray(ice_servers) ? ice_servers : []);
    }).catch(() => {});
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
        let registered: Device | undefined;
        try {
          ({ device: registered } = await registerDevice({
            id: localDeviceId,
            name: localName,
            os,
            version: APP_VERSION,
            // Preserve a server-side revocation across automatic desktop restarts.
            allow_remote_control: hostConfig.allow_remote_control ? undefined : false,
          }));
        } catch (error) {
          if (!(error instanceof ApiError) || error.status !== 403 || error.code !== "device_owned_by_another_account" || !currentAccount()) throw error;
          const identity = await loadDesktopDeviceIdentity(preferenceScope, true);
          if (identity.id === localDeviceId) throw error;
          if (currentAccount()) setDesktopIdentity({ scope: preferenceScope, identity });
          return;
        }
        if (!currentAccount()) return;
        void refreshDevices();
        void updatePolicies.refresh();

        const freshLogin = interactiveLogin.current;
        interactiveLogin.current = false;
        if (hostConfig.allow_remote_control && registered?.allow_remote_control === false) {
          setHostConfig(current => ({ ...current, allow_remote_control: false }));
          void invokeTauri("stop_host_agent");
          return;
        }
        if (hostConfig.allow_remote_control) {
          // Leave live sessions alone. Only the interactive sign-in flow can
          // replace a previous login for this account on an offline device.
          const reconcile = localPlatform() === "windows" && registered?.id === localDeviceId
            && registered.allow_remote_control && registered.online === false;
          const sync = reconcile ? (freshLogin ? "login" : "restore") : undefined;
          try {
            await startHost(localDeviceId, localName, sync);
          } catch (error) {
            if (!reconcile) throw error;
            if (currentAccount()) {
              setServiceSyncFailed(true);
              void refreshDevices();
            }
          }
        }
      })().catch(error => {
        if (currentAccount()) setDesktopIdentityError(error instanceof Error ? error.message : String(error));
      });
    }

    // A fleet of hosts may heartbeat at once. Collapse bursts into one read,
    // but hide protected previews immediately, even on a slow HTTP connection.
    let statusRefresh: number | undefined;
    const sock = new SignalingSocket("controller");
    setProtocolMismatch(false);
    sock.onMessage((msg) => {
      if (!currentAccount()) return;
      if (msg.type === "protocol.error") {
        setProtocolMismatch(true);
      } else if (msg.type === "ws.ready") {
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
        if (msg.privacy_active && msg.device_id) hidePreview(msg.device_id);
        if (!isSubWindow && document.hidden) return;
        statusRefresh ??= window.setTimeout(() => {
          statusRefresh = undefined;
          if (currentAccount()) void refreshDevices();
        }, 100);
      }
    });
    sock.connect();

    let pollTimer: number | null = null;
    let lastRefresh = -Infinity;
    const refreshAll = () => {
      if (document.hidden) {
        lastRefresh = -Infinity;
        return;
      }
      if (performance.now() - lastRefresh < 500) return;
      lastRefresh = performance.now();
      refreshAccountSync();
      void updatePolicies.refresh();
      void refreshDevices();
      void refreshHealth();
    };
    if (!isSubWindow) {
      window.addEventListener("focus", refreshAll);
      document.addEventListener("visibilitychange", refreshAll);
      pollTimer = window.setInterval(refreshAll, 15_000);
    }

    return () => {
      active = false;
      if (!isSubWindow) {
        window.removeEventListener("focus", refreshAll);
        document.removeEventListener("visibilitychange", refreshAll);
      }
      if (pollTimer !== null) {
        window.clearInterval(pollTimer);
      }
      window.clearTimeout(statusRefresh);
      sock.close();
    };
  }, [user?.id, mode, isSubWindow, localDeviceId, preferenceScope, syncServer, updatePolicies.refresh, refreshDevices, hidePreview]);

  useEffect(() => {
    if (isSubWindow) return;
    const refreshPrefs = (e: StorageEvent) => {
      if (e.key === LOCAL_CONTROLLER_KEY) setPrefs(loadControllerPrefs());
    };
    window.addEventListener("storage", refreshPrefs);
    return () => window.removeEventListener("storage", refreshPrefs);
  }, [isSubWindow]);

  const handlePrefsChange = (next: ControllerPreferences) => {
    saveControllerPrefs(prefs, next);
    setPrefs(loadControllerPrefs());
  };

  const deviceUpdates = useRef(Promise.resolve());
  const handleHostConfigChange = (next: LocalHostConfig) => hostSettingsStore.save(next, async current => {
    if (!user || mode !== "desktop" || !localDeviceId) return;
    if (!next.allow_remote_control) void invokeTauri("stop_host_agent");
    const sync = deviceUpdates.current.then(async () => {
      if (!current()) return;
      await updateDevice(localDeviceId, { allow_remote_control: next.allow_remote_control });
      if (!current()) return;
      void refreshDevices();
      if (next.allow_remote_control) {
        const { name } = await localIdentity();
        if (!current()) return;
        const restore = !hostConfig.allow_remote_control && localPlatform() === "windows" && winSvc?.running;
        await startHost(localDeviceId, name, restore ? "restore" : undefined);
      }
    });
    deviceUpdates.current = sync.catch(() => {});
    await sync;
  });

  const installService = async (config?: LocalHostConfig) => {
    const token = getStoredToken();
    const current = () => token && token === getStoredToken() && syncServer === getServerBaseUrl();
    if (!current() || !localDeviceId || !hostConfig.allow_remote_control) throw new Error(tr("serviceLoginRequired"));
    // Persist the locally approved draft before the service reads it. The
    // explicit service start below replaces the usual background host sync.
    if (config) {
      if (!await hostSettingsStore.save(config, async () => {})) throw new Error(tr("saveFailed"));
      await deviceUpdates.current;
      if (!current()) throw new Error(tr("serviceLoginRequired"));
    }
    const { name, os } = await localIdentity();
    if (!current()) throw new Error(tr("serviceLoginRequired"));
    const { device } = await registerDevice({ id: localDeviceId, name, os, version: APP_VERSION });
    if (!current() || device?.id !== localDeviceId || !device.allow_remote_control) throw new Error(tr("serviceLoginRequired"));
    const credential = await startHost(localDeviceId, name);
    if (!credential || !current()) throw new Error(tr("serviceNotReady"));
    const result = await invokeTauriStrict<WinServiceStatus>("install_windows_service", {
      session: { serverUrl: syncServer, deviceId: localDeviceId, token: credential },
    });
    if (!current()) throw new Error(tr("serviceLoginRequired"));
    setServiceSyncFailed(false);
    void refreshDevices();
    return result;
  };

  const handleLogout = () => {
    interactiveLogin.current = false;
    setHostRunning(null);
    setServiceSyncFailed(false);
    setWinSvc(null);
    void invokeTauri("stop_host_agent");
    revokeBrowserSession();
    setStoredToken("");
    setUser(null);
    setInitialGuide(false);
    setActiveTab("devices");
    setAboutRequest(0);
    setSyncReady(false);
    setSyncError("");
    setProtocolMismatch(false);
    setDesktopIdentityError("");
    hostSettingsStore.clearError();
    setTheme(getSavedTheme());
    resetDevices();
    ++iceRequest.current;
    setIceServers([]);
    setAssistanceCode(undefined);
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

  const [pairing,setPairing] = useState<PairingTarget>();
  useEffect(() => setPairing(undefined), [preferenceScope]);
  const withPairing = (device:PairingTarget["device"], resume:()=>void) => {
    const current = () => preferenceScope && preferenceScope === accountSyncOwner();
    void controllerKey(device.id).then(() => {
      if (current()) resume();
    }, () => {
      if (current()) setPairing({ device, resume: () => { if (current()) resume(); } });
    });
  };
  const handleConnectDevice = (d: Pick<Device, "id" | "name" | "os"> & Partial<Pick<Device, "resolution" | "refresh_rate">>, viewOnly = false) => withPairing(d, () => {
    updateDevicePreference(d.id, { connectedAt: Date.now() });
    const openStream = () => openDisplayWindow(mode, d, { viewOnly }).catch(() => setActiveStreamDevice({ ...d, viewOnly }));
    if (mode === "desktop") {
      const streamPrefs = preferencesForDevice(d.id, prefs);
      const display = devices.find(device => device.id === d.id) ?? d;
      const cmdCtrlSwap = shouldSwapCmdCtrl(prefs.cmdCtrlSwap, isApplePlatform(), d.os);
      void invokeTauri<boolean>("open_native_viewer", {
        request: {
          deviceId: d.id,
          accountScope: preferenceScope,
          deviceName: d.name,
          deviceOs: d.os ?? "",
          deviceResolution: display.resolution,
          deviceRefresh: display.refresh_rate,
          viewOnly,
          token: getStoredToken(),
          serverUrl: getServerBaseUrl(),
          quality: streamPrefs.quality,
          fpsCap: streamPrefs.fpsCap,
          audioEnabled: prefs.defaultAudioOn,
          clipboardMode: prefs.desktopClipboardMode,
          abrEnabled: prefs.abrEnabled,
          videoLimitKbps: prefs.videoLimitKbps,
          cmdCtrlSwap,
          chroma444: streamPrefs.chroma === "444",
          codec: prefs.codec,
          hdr10: streamPrefs.hdr10 && hasHDR10Viewer(mode) && hdrCompatible(streamPrefs),
          smartMouseMode: streamPrefs.smartMouseMode,
          transportMode: prefs.transportMode,
          theme,
        },
      }).then((nativeOk) => {
        if (nativeOk !== true) void openStream();
      });
      return;
    }
    void openStream();
  });

  const closeWindow = () => {
    if (mode === "desktop") void invokeTauri("close_current_window");
    else window.close();
  };

  const handleOpenTool = (device: Device, tool: HeadlessMode, notify?: (message: string) => void) => withPairing(device, () => {
    // Forwarding changes are restricted to dedicated desktop tool windows.
    void openToolWindow(mode, device, tool, { notify: tool === "port_forward" ? notify : undefined }).then((opened) => {
      if (!opened && tool !== "port_forward") setActiveToolTarget({ device, tool });
    });
  });

  if (!authReady) {
    return (
      <div className="min-h-screen flex items-center justify-center bg-background text-[13px] text-muted-foreground">
        {tr("startingXdesk")}
      </div>
    );
  }

  if (!user) {
    return (
      <LoginPage
        mode={mode}
        hostAllowed={mode === "desktop" && !isSubWindow && hostConfig.allow_remote_control}
        health={health}
        theme={theme}
        onThemeChange={setTheme}
        onLoginIntent={() => cancelRestore.current()}
        checkingHealth={checkingHealth}
        onRetry={refreshHealth}
        onServerUrlChange={acceptServerHealth}
        onSuccess={(u) => { interactiveLogin.current = true; setUser(u); }}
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
      <PageBoundary fallback={<WindowLoading dark={false} />}>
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
      </PageBoundary>
    );
  }

  const streamTarget = activeStreamDevice ?? (streamDeviceId
    ? devices.find((d) => d.id === streamDeviceId) ?? { id: streamDeviceId, name: streamDeviceId, os: "" }
    : null);

  if (streamTarget) {
    return (
      <PageBoundary fallback={<WindowLoading dark />}>
        <StreamPage
          key={streamTarget.id}
          mode={mode}
          device={streamTarget}
          assistanceCode={assistanceCode}
          initialViewOnly={activeStreamDevice?.viewOnly}
          iceServers={iceServers}
          prefs={preferencesForDevice(streamTarget.id, prefs)}
          onDevicePrefsChange={assistanceCode ? undefined : stream => { updateDevicePreference(streamTarget.id, { stream }); }}
          onDisconnect={() => {
            if (streamDeviceId) {
              if (window.parent !== window) {
                window.parent.postMessage("xdesk.stream.closed", location.origin);
                return;
              }
              closeWindow();
              return;
            }
            setAssistanceCode(undefined);
            setActiveStreamDevice(null);
          }}
        />
      </PageBoundary>
    );
  }

  const closeInitialGuide = (tab: NavTab, section?: "about") => {
    setAboutRequest(current => section === "about" ? current + 1 : 0);
    if (initialGuide && tab !== "guide") {
      completeOnboarding();
      setInitialGuide(false);
    }
    setActiveTab(tab);
  };
  const hostSettings = mode === "desktop" && (
    <LocalHostPage
      hostState={hostState}
      winSvc={winSvc}
      setWinSvc={setWinSvc}
      onInstallService={installService}
      serviceSyncFailed={serviceSyncFailed}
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
      {pairing && <Pairing {...pairing} close={() => setPairing(undefined)} />}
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
        hostState={hostState}
        guideNeedsAttention={mode === "desktop" && hostConfig.allow_remote_control && (hostState === "stopped" || hostState === "offline" || hostNeedsSetup || serviceSyncFailed)}
      >
        {hostSettingsStore.error && (activeTab === "local-host" || activeTab === "guide") && (
          <p role="alert" className="mb-3 rounded-md border border-error-border bg-error-surface px-3 py-2 text-xs text-error-text">{tr(hostSettingsStore.error)}</p>
        )}
        {(protocolMismatch || syncError) && <p role="alert" className="mb-3 rounded-md border border-error-border bg-error-surface px-3 py-2 text-xs text-error-text">{protocolMismatch ? tr("protocolMismatch") : tr("operationFailed", syncError)}</p>}
        <PageBoundary key={activeTab}>
          <div className="animate-page-enter">
            {activeTab === "devices" && (
              <DevicesPage
                onPair={(device, local) => setPairing({device,local})}
                mode={mode}
                devices={devices}
                loading={deviceListStatus === "loading"}
                loadFailed={deviceListStatus === "error"}
                localDeviceId={localDeviceId}
                serverVersion={health?.version}
                onRefresh={refreshDevices}
                onAssist={code => {
                  setAssistanceCode(code);
                  setActiveStreamDevice({ id: "assistance", name: tr("assistance"), os: "desktop" });
                }}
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
                key={user.id}
                aboutRequest={aboutRequest}
                user={user}
                serverVersion={health?.version}
                onIceConfigUpdated={refreshIce}
                onLogout={handleLogout}
              />
            )}
          </div>
        </PageBoundary>
      </AppShell>
    </UpdatePolicyContext.Provider>
  );
}
