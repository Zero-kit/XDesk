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

export interface DisplayMode {
  width: number;
  height: number;
  refresh_rate: number;
}

export interface RemoteDisplay {
  name_en?: string;
  id: number;
  name: string;
  width: number;
  height: number;
  refresh_rate: number;
  is_main: boolean;
  is_virtual: boolean;
  managed?: boolean;
  modes?: DisplayMode[];
}

type DeviceTarget = { id: string; name: string };
interface StreamOptions {
  display?: number;
  extend?: boolean;
  secondary?: boolean;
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
    ...(dockToken ? { dockToken } : {}),
  };
}

export function streamUrl(device: DeviceTarget, options: StreamOptions) {
  const url = new URL(location.pathname, location.origin);
  url.searchParams.set("stream", device.id);
  if (options.display != null) url.searchParams.set("display", String(options.display));
  if (options.extend) url.searchParams.set("extend", "1");
  if (options.secondary) url.searchParams.set("secondary", "1");
  if (options.dockToken) url.searchParams.set("dock", options.dockToken);
  return url.href;
}

export async function openDisplayWindow(mode: ClientMode, device: DeviceTarget, options: StreamOptions) {
  if (mode === "desktop") {
    await invokeTauriStrict("open_stream_window", {
      deviceId: device.id, deviceName: device.name, displayId: options.display,
      screenIndex: options.screenIndex, extend: options.extend, secondary: options.secondary, dockToken: options.dockToken,
    });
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
