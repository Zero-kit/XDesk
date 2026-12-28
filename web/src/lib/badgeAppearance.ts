import { setLanguage, type Locale } from "../i18n/index.ts";
import { applyTheme, getSavedTheme, type ThemeMode } from "./theme";

// The badge has no account session. Only share appearance while the main window is open.
const channelName = "xdesk-host-badge-appearance";

export function publishBadgeAppearance(theme: ThemeMode, language: Locale) {
  if (typeof BroadcastChannel === "undefined") return;
  const channel = new BroadcastChannel(channelName);
  const publish = () => channel.postMessage({ theme, language });
  channel.onmessage = event => { if (event.data === "ready") publish(); };
  publish();
  return () => channel.close();
}

export function followBadgeAppearance() {
  const scheme = window.matchMedia("(prefers-color-scheme: dark)");
  const channel = typeof BroadcastChannel === "undefined" ? null : new BroadcastChannel(channelName);
  let theme: ThemeMode | undefined;
  const apply = () => applyTheme(theme ?? getSavedTheme(), false);
  if (channel) {
    channel.onmessage = ({ data }) => {
      if (!data || !["light", "dark", "system"].includes(data.theme) ||
          !["zh-CN", "en-US"].includes(data.language)) return;
      theme = data.theme;
      setLanguage(data.language, false);
      apply();
    };
    channel.postMessage("ready");
  }
  apply();
  scheme.addEventListener("change", apply);
  window.addEventListener("storage", apply);
  return () => {
    channel?.close();
    scheme.removeEventListener("change", apply);
    window.removeEventListener("storage", apply);
  };
}
