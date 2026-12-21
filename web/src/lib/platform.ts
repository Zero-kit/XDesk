import { tr } from "../i18n/index.ts";
import type { DesktopInfo } from "./deviceOs.ts";
import { DEFAULT_SERVER_URL } from "./product.ts";

export type ClientMode = "desktop" | "web";

export function localPlatform(): "windows" | "macos" | "linux" {
  if (typeof navigator === "undefined") return "linux";
  if (/windows/i.test(navigator.userAgent) || /^Win/i.test(navigator.platform)) return "windows";
  return /Mac|iPhone|iPad|iPod/i.test(navigator.platform || navigator.userAgent) ? "macos" : "linux";
}

export function isApplePlatform(): boolean {
  return localPlatform() === "macos";
}

export function primaryShortcut(key: string, shift = false) {
  if (isApplePlatform()) return (shift ? "⌘⇧" : "⌘") + key;
  return (shift ? "Ctrl+Shift+" : "Ctrl+") + key;
}

export function getDesktopInfo() {
  return invokeTauri<DesktopInfo>("get_device_info");
}

export function isMacDesktop(mode: ClientMode): boolean {
  return mode === "desktop" && isApplePlatform();
}

export function isTauriRuntime(): boolean {
  return typeof window !== "undefined" && "__TAURI_INTERNALS__" in window;
}

export function getClientMode(): ClientMode {
  if (typeof window === "undefined") return "web";
  const params = new URLSearchParams(window.location.search);
  const override = params.get("mode");
  if (override === "desktop" || override === "web") {
    sessionStorage.setItem("xdesk_mode_override", override);
    return override;
  }
  const saved = sessionStorage.getItem("xdesk_mode_override");
  if (saved === "desktop" || saved === "web") {
    return saved;
  }
  return isTauriRuntime() ? "desktop" : "web";
}

const CUSTOM_SERVER_KEY = "xdesk_custom_server_url";

function getCustomServerUrl(): string {
  if (typeof window === "undefined") return "";
  return (localStorage.getItem(CUSTOM_SERVER_KEY) || "").trim();
}

export function setCustomServerUrl(url: string): void {
  const clean = url.trim().replace(/\/+$/, "");
  if (clean) {
    localStorage.setItem(CUSTOM_SERVER_KEY, clean);
  } else {
    localStorage.removeItem(CUSTOM_SERVER_KEY);
  }
}

export function getDefaultDesktopServerUrl(): string {
  const envUrl = (import.meta.env.VITE_SERVER_URL as string | undefined)?.trim();
  if (envUrl) return envUrl.replace(/\/+$/, "");
  if (typeof window !== "undefined" && window.location.origin.startsWith("http")) {
    return window.location.origin;
  }
  return DEFAULT_SERVER_URL;
}

export function getServerBaseUrl(): string {
  if (getClientMode() === "desktop") {
    const custom = getCustomServerUrl();
    if (custom) return custom;
    return getDefaultDesktopServerUrl();
  }
  if (typeof window !== "undefined" && window.location.origin.startsWith("http")) {
    return window.location.origin;
  }
  return DEFAULT_SERVER_URL;
}

export function getWsBaseUrl(): string {
  const base = getServerBaseUrl();
  if (base.startsWith("https://")) {
    return "wss://" + base.slice("https://".length);
  }
  if (base.startsWith("http://")) {
    return "ws://" + base.slice("http://".length);
  }
  return base;
}

export async function invokeTauri<T>(cmd: string, args?: Record<string, unknown>): Promise<T | null> {
  if (!isTauriRuntime()) return null;
  try {
    const { invoke } = await import("@tauri-apps/api/core");
    return await invoke<T>(cmd, args);
  } catch {
    return null;
  }
}

export async function invokeTauriStrict<T>(cmd: string, args?: Record<string, unknown>): Promise<T> {
  if (!isTauriRuntime()) {
    throw new Error(tr("desktopClientRequired"));
  }
  const { invoke } = await import("@tauri-apps/api/core");
  return await invoke<T>(cmd, args);
}
