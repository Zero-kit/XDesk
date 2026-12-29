import { useRef, useState } from "react";
import { getServerBaseUrl, invokeTauri, invokeTauriStrict, isTauriRuntime } from "../lib/platform";
import { getStoredToken } from "../lib/api";
import { DEFAULT_HOST_CONFIG, RESTRICTED_HOST_CONFIG, type LocalHostConfig } from "../lib/prefs";

function keepForwardSettings(current: LocalHostConfig, next: LocalHostConfig): LocalHostConfig {
  return { ...next, port_forward: current.port_forward, port_forward_revision: current.port_forward_revision };
}

export function useHostSettings() {
  const [config, setConfig] = useState(isTauriRuntime() ? RESTRICTED_HOST_CONFIG : DEFAULT_HOST_CONFIG);
  const [error, setError] = useState<"hostSaveFailed" | "hostSyncFailed" | "autoStartFailed" | null>(null);
  const writes = useRef(Promise.resolve());
  const sequence = useRef(0);
  const committed = useRef(0);

  // Show the switch immediately. Serialize local writes independently of network latency.
  function save(next: LocalHostConfig, onApplied: (current: () => boolean) => Promise<void>) {
    const request = ++sequence.current;
    const token = getStoredToken();
    const server = getServerBaseUrl();
    const sameSession = () => server === getServerBaseUrl() && token === getStoredToken();
    const current = () => request === committed.current && sameSession();
    setError(null);
    setConfig(old => keepForwardSettings(old, next));
    const write = writes.current.then(async () => {
      try {
        if (isTauriRuntime()) await invokeTauriStrict("update_host_config", { config: next });
        // A later write may fail. Keep this configuration active until another succeeds.
        committed.current = request;
      } catch (error) {
        const saved = await invokeTauri<LocalHostConfig>("get_host_config") ?? RESTRICTED_HOST_CONFIG;
        if (request === sequence.current) {
          setConfig(old => keepForwardSettings(old, saved));
          if (sameSession()) setError(String(error).startsWith("auto_start:") ? "autoStartFailed" : "hostSaveFailed");
        }
        return false;
      }
      return true;
    });
    writes.current = write.then(() => {});
    return write.then(saved => {
      if (saved && current()) {
        void onApplied(current).catch(() => {
          if (current() && request === sequence.current) setError("hostSyncFailed");
        });
      }
      return saved;
    });
  }

  return { config, setConfig, error, save, clearError: () => setError(null) };
}
