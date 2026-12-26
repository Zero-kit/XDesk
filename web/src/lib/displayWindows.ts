import { isMobileOs } from "./deviceOs.ts";
import { DISPLAY_PRESETS } from "./product.ts";
import type { DisplayMode, RemoteDisplay } from "./displayProtocol.ts";
export type { DisplayMode, RemoteDisplay } from "./displayProtocol.ts";
import { locale, tr } from "../i18n/index.ts";
import { type ClientMode, invokeTauriStrict } from "./platform.ts";

export function displayLabel(display: RemoteDisplay): string {
  return locale() === "en-US" && display.name_en ? display.name_en : display.name;
}

export function displayTip(display: RemoteDisplay): string {
  const { width, height, refresh_rate: hz } = display;
  const size = width > 0 && height > 0 ? `${width}×${height}` : "";
  const spec = size + (hz > 0 ? `${size ? "@" : ""}${hz}Hz` : "");
  const badges = [display.is_main && tr("primary"), display.is_virtual && tr("virtual")].filter(Boolean).join(" / ");
  const name = [displayLabel(display), spec].filter(Boolean).join(" · ");
  if (!badges) return name;
  return locale() === "en-US" ? `${name} (${badges})` : `${name}（${badges}）`;
}

type DeviceTarget = { id: string; name: string; os?: string };
export interface StreamOptions {
  display?: number;
  extend?: boolean;
  secondary?: boolean;
  viewOnly?: boolean;
  mobileShare?: boolean;
  screenIndex?: number;
  dockToken?: string;
  parentHwnd?: number;
  nativeDock?: boolean;
}

export function streamDeviceId(): string | null {
  if (typeof window === "undefined") return null;
  const desktop = window as Window & { __XDESK_STREAM_DEVICE_ID__?: string };
  return new URLSearchParams(window.location.search).get("stream") || desktop.__XDESK_STREAM_DEVICE_ID__?.trim() || null;
}

export function streamOptions(): StreamOptions {
  const injected = (window as Window & { __XDESK_STREAM_OPTIONS__?: StreamOptions }).__XDESK_STREAM_OPTIONS__;
  if (injected) return injected;
  const params = new URLSearchParams(location.search);
  const dockToken = params.get("dock");
  return {
    display: Number(params.get("display")) || undefined,
    extend: params.get("extend") === "1",
    secondary: params.get("secondary") === "1",
    ...(params.get("share") === "1" ? { mobileShare: true } : {}),
    ...(params.has("view") ? { viewOnly: params.get("view") === "1" } : {}),
    ...(dockToken ? { dockToken } : {}),
  };
}

export function streamUrl(device: DeviceTarget, options: StreamOptions) {
  const url = new URL(location.pathname, location.origin);
  url.searchParams.set("stream", device.id);
  // Device metadata may arrive after the first offer in a new tab.
  if (isMobileOs(device.os)) url.searchParams.set("share", "1");
  if (options.display != null) url.searchParams.set("display", String(options.display));
  if (options.extend) url.searchParams.set("extend", "1");
  if (options.secondary) url.searchParams.set("secondary", "1");
  if (options.viewOnly != null) url.searchParams.set("view", options.viewOnly ? "1" : "0");
  if (options.dockToken) url.searchParams.set("dock", options.dockToken);
  return url.href;
}

export async function openDisplayWindow(mode: ClientMode, device: DeviceTarget, options: StreamOptions) {
  if (mode === "desktop") {
    const opened = await invokeTauriStrict<boolean>("open_stream_window", {
      deviceId: device.id, deviceName: device.name, displayId: options.display,
      screenIndex: options.screenIndex, extend: options.extend, secondary: options.secondary, viewOnly: options.viewOnly, dockToken: options.dockToken,
    });
    if (!opened) throw new Error(tr("displayWindowFailed"));
  } else if (!window.open(streamUrl(device, options), "_blank")) {
    throw new Error(tr("allowPopups"));
  }
}

export const displayDockMime = "application/x-xdesk-display";

// Closing one detached view must not restore the tab while another view
// of the same display still owns a detach token.
export function finishDisplayDetach(pending: Map<string, number>, token: string, id: number): boolean {
  if (pending.get(token) !== id) return false;
  pending.delete(token);
  return ![...pending.values()].includes(id);
}

export function displayModeKey(mode: DisplayMode): string {
  return `${mode.width}×${mode.height} @ ${mode.refresh_rate} Hz`;
}

export function extensionModeChoices(displays: RemoteDisplay[], activeId: number | null) {
  const known = displays.filter(display => display.managed && display.modes?.length);
  const reference = known.find(display => display.id === activeId) ?? known[0];
  const supported = reference?.modes ?? [];
  const supportedKeys = new Set(supported.map(displayModeKey));
  const presets = supported.length === 0
    ? DISPLAY_PRESETS
    : DISPLAY_PRESETS.filter(mode => supportedKeys.has(displayModeKey(mode)));
  return { presets, supported };
}
