import { useCallback, useEffect, useRef, useState } from "react";
import { ApiError, fetchHealth, fetchMe, getStoredToken, type HealthInfo, type User } from "../lib/api";
import { getServerBaseUrl, invokeTauri, syncDesktopServerTlsState } from "../lib/platform";
import type { LocalHostConfig } from "../lib/prefs";

export function useSessionStartup(setHostConfig: (config: LocalHostConfig) => void) {
  const [health, setHealth] = useState<HealthInfo | null>(null);
  const [checkingHealth, setCheckingHealth] = useState(true);
  const [user, setUser] = useState<User | null>(null);
  const [authReady, setAuthReady] = useState(false);
  const cancelRestore = useRef<() => void>(() => {});
  const pending = useRef<{ server: string; controller: AbortController; done: Promise<void> }>();

  const refreshHealth = useCallback(() => {
    const server = getServerBaseUrl();
    if (pending.current?.server === server) return pending.current.done;
    pending.current?.controller.abort();
    setCheckingHealth(true);
    const controller = new AbortController();
    const timer = window.setTimeout(() => controller.abort(), 5_000);
    const done = fetchHealth(controller.signal).catch(() => null).then(result => {
      if (pending.current?.controller === controller && server === getServerBaseUrl()) setHealth(result);
    }).finally(() => {
      window.clearTimeout(timer);
      if (pending.current?.controller === controller) {
        pending.current = undefined;
        setCheckingHealth(false);
      }
    });
    pending.current = { server, controller, done };
    return done;
  }, []);

  useEffect(() => {
    let cancelled = false;
    let retry: number | undefined;
    let auth: AbortController | undefined;
    const token = getStoredToken();
    const server = getServerBaseUrl();
    let restoring = true;
    cancelRestore.current = () => {
      restoring = false;
      window.clearTimeout(retry);
      auth?.abort();
    };
    const current = () => restoring && !cancelled && token === getStoredToken() && server === getServerBaseUrl();

    // The login screen can edit an unreachable address while the probe runs.
    const configReady = Promise.all([
      syncDesktopServerTlsState(),
      invokeTauri<LocalHostConfig>("get_host_config").then(config => {
        if (!cancelled && config) setHostConfig(config);
      }),
    ]);

    void configReady.then(() => {
      if (!cancelled) void refreshHealth();
    });

    async function restore() {
      await configReady;
      if (!current()) return;
      auth = new AbortController();
      const timer = window.setTimeout(() => auth?.abort(), 8_000);
      try {
        const { user: restored } = await fetchMe(auth.signal);
        await configReady;
        if (current()) setUser(restored);
      } catch (error) {
        await configReady;
        // A 401 is handled by the API client. Only retry transient failures for this session.
        if (current() && !(error instanceof ApiError && error.status === 401)) {
          retry = window.setTimeout(() => {
            if (!current()) return;
            void refreshHealth();
            void restore();
          }, 3_000);
        }
      } finally {
        window.clearTimeout(timer);
        if (!cancelled) setAuthReady(true);
      }
    }
    if (token) void restore();
    else void configReady.then(() => {
      if (!cancelled) setAuthReady(true);
    });

    return () => {
      cancelled = true;
      cancelRestore.current();
      pending.current?.controller.abort();
      pending.current = undefined;
    };
  }, [refreshHealth, setHostConfig]);

  function acceptServerHealth(result: HealthInfo) {
    pending.current?.controller.abort();
    pending.current = undefined;
    setHealth(result);
    setCheckingHealth(false);
  }

  return { health, checkingHealth,
    refreshHealth, acceptServerHealth, cancelRestore, authReady, user, setUser };
}
