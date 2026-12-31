import type { InvokeArgs, InvokeOptions } from "@tauri-apps/api/core";
import { readBrowserStorage, writeBrowserStorage } from "./browserStorage.ts";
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

export function streamShortcuts() {
  const modifier = isApplePlatform() ? "⌃⌥" : "Ctrl+Alt+";
  return {
    toolbar: primaryShortcut("H", true),
    metrics: primaryShortcut("I", true),
    mouseLock: modifier + "L",
    mouseAuto: modifier + (isApplePlatform() ? "⇧L" : "Shift+L"),
    viewOnly: modifier + "V",
  };
}

export function getDesktopInfo() {
  return invokeTauri<DesktopInfo>("get_device_info");
}

export function isMacDesktop(mode: ClientMode): boolean {
  return mode === "desktop" && isApplePlatform();
}

// The native viewer checks the current display and decoder at runtime.
export function hasHDR10Viewer(mode: ClientMode): boolean {
  const platform = localPlatform();
  return mode === "desktop" && (platform === "windows" || platform === "macos");
}

export function isTauriRuntime(): boolean {
  return typeof window !== "undefined" && "__TAURI_INTERNALS__" in window;
}

export function getClientMode(): ClientMode {
  if (typeof window === "undefined") return "web";
  const params = new URLSearchParams(window.location.search);
  const override = params.get("mode");
  if (override === "desktop" || override === "web") {
    try { sessionStorage.setItem("xdesk_mode_override", override); } catch { /* The URL still supplies the override. */ }
    return override;
  }
  try {
    const saved = sessionStorage.getItem("xdesk_mode_override");
    if (saved === "desktop" || saved === "web") return saved;
  } catch { /* Use the current runtime when storage is unavailable. */ }
  return isTauriRuntime() ? "desktop" : "web";
}

const CUSTOM_SERVER_KEY = "xdesk_custom_server_url";

export interface DesktopServerTlsState {
  server_url: string;
  certificate_sha256?: string | null;
  proxy_base_url?: string | null;
}

let desktopTlsState: DesktopServerTlsState | null = null;

export function applyDesktopServerTlsState(state: DesktopServerTlsState | null): void {
  desktopTlsState = state;
}

export async function syncDesktopServerTlsState(): Promise<DesktopServerTlsState | null> {
  if (!isTauriRuntime()) return null;
  const state = await invokeTauri<DesktopServerTlsState>("get_server_tls_state");
  desktopTlsState = state;
  return state;
}

function canonicalServerUrl(server: string): string {
  return normalizeServerUrl(server) ?? server.trim().replace(/\/+$/, "");
}

export function desktopServerPin(server = getServerBaseUrl()): string | null {
  if (!isTauriRuntime() || !desktopTlsState?.certificate_sha256) return null;
  const target = normalizeServerUrl(server);
  const saved = normalizeServerUrl(desktopTlsState.server_url);
  return target?.startsWith("https://") && saved && new URL(target).origin === new URL(saved).origin
    ? desktopTlsState.certificate_sha256 : null;
}

// Match the Android login field: a host or host:port implies HTTPS.
export function normalizeServerUrl(input: string): string | null {
  const value = input.trim();
  if (!value || /[\s\\?#]/.test(value)) return null;
  const base = value.includes("://") ? value : "https://" + value;
  const authority = /^https?:\/\/([^/]+)/i.exec(base)?.[1];
  if (!authority || authority.includes("@") || authority.endsWith(":")) return null;
  try {
    const url = new URL(base);
    if (url.port === "0") return null;
    return url.href.replace(/\/+$/, "");
  } catch {
    return null;
  }
}

export function isLoopbackServerUrl(value: string): boolean {
  const { hostname } = new URL(value);
  const host = hostname.replace(/\.$/, "");
  return host === "localhost" || host.endsWith(".localhost") ||
    /^127\.(?:\d{1,3}\.){2}\d{1,3}$/.test(host) || host === "[::1]" || host.startsWith("[::ffff:7f") ||
    host === "0.0.0.0" || host === "[::]";
}

export function getCustomServerUrl(): string {
  if (typeof window === "undefined") return "";
  return (readBrowserStorage(CUSTOM_SERVER_KEY) || "").trim();
}

export function setCustomServerUrl(url: string): void {
  const clean = url.trim().replace(/\/+$/, "");
  writeBrowserStorage(CUSTOM_SERVER_KEY, clean || null);
}

export function getDefaultDesktopServerUrl(): string {
  const envUrl = (import.meta.env.VITE_SERVER_URL as string | undefined)?.trim();
  if (envUrl) return normalizeServerUrl(envUrl) ?? envUrl;
  if (!isTauriRuntime() && typeof window !== "undefined" && window.location.origin.startsWith("http")) {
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

export function getServerTransportBaseUrl(server = getServerBaseUrl()): string {
  if (desktopServerPin(server)) {
    // Never retry a pinned origin over the WebView's system trust store.
    if (!desktopTlsState?.proxy_base_url) throw new Error(tr("serverUnreachable"));
    const stored = canonicalServerUrl(desktopTlsState.server_url);
    const base = desktopTlsState.proxy_base_url.replace(/\/+$/, "");
    const suffix = stored.slice(new URL(stored).origin.length);
    if (!base.endsWith(suffix)) throw new Error(tr("serverUnreachable"));
    const target = canonicalServerUrl(server);
    return base.slice(0, base.length - suffix.length) + target.slice(new URL(target).origin.length);
  }
  return server;
}

export function getWsBaseUrl(): string {
  const base = getServerTransportBaseUrl();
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

export async function invokeTauriStrict<T>(cmd: string, args?: InvokeArgs, options?: InvokeOptions): Promise<T> {
  if (!isTauriRuntime()) {
    throw new Error(tr("desktopClientRequired"));
  }
  const { invoke } = await import("@tauri-apps/api/core");
  return await invoke<T>(cmd, args, options);
}
