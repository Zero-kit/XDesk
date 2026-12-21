import { formatOsName } from "./deviceOs.ts";
import { tr, translate } from "../i18n/index.ts";

export interface DesktopInfo {
  hostname: string;
  os: string;
  arch: string;
}

function desktopInfo(ua: string): DesktopInfo | undefined {
  const match = ua.trim().match(/^(.+?)\s+·\s+(macos|darwin|windows|linux)\s*\(([^()]+)\)$/i);
  return match ? { hostname: match[1].trim(), os: match[2], arch: match[3].trim() } : undefined;
}

// Older releases saved the UI label as the device name, in the language used at login.
const genericNames = new Set(
  (["xdeskDesktopClient", "xdeskDesktopLabel", "xdeskWebClient", "webClient"] as const)
    .flatMap(key => [translate("zh-CN", key), translate("en-US", key)])
    .map(name => name.toLowerCase()),
);

export function sessionIdentity(deviceName: string, ua: string, currentDesktop?: DesktopInfo | null) {
  const saved = deviceName.trim();
  const name = genericNames.has(saved.toLowerCase()) ? "" : saved;
  const desktop = desktopInfo(ua) ?? currentDesktop;
  if (desktop) {
    const title = name || desktop.hostname || tr("unknownDevice");
    const os = formatOsName(desktop.os);
    const client = tr("sessionDesktop", desktop.arch ? `${os} (${desktop.arch})` : os);
    return { title, client };
  }
  const client = sessionClient(ua);
  if (name) return { title: name, client: name === client ? "" : client };
  return { title: client, client: "" };
}

export function sessionClient(ua: string): string {
  const desktop = desktopInfo(ua);
  if (desktop) return tr("desktopPrefix") + formatOsName(desktop.os);
  if (/XDesk[- ]Android/i.test(ua)) return tr("sessionMobile", "Android");
  const os = /iPad/.test(ua)
    ? "iPadOS"
    : /iPhone|iPod/.test(ua)
      ? "iOS"
      : /Android/i.test(ua)
        ? "Android"
        : /Windows/i.test(ua)
          ? "Windows"
          : /Macintosh|Mac OS X|Darwin/i.test(ua)
            ? "macOS"
            : /Linux/i.test(ua)
              ? "Linux"
              : "";
  const app = /XDesk|Tauri/i.test(ua)
    ? "XDesk"
    : /Edg(e|A|iOS)?\//.test(ua)
      ? "Edge"
      : /OPR\//.test(ua)
        ? "Opera"
        : /Firefox|FxiOS/.test(ua)
          ? "Firefox"
          : /Chrome|CriOS/.test(ua)
            ? "Chrome"
            : /Version\/.+Safari/.test(ua)
              ? "Safari"
              : /okhttp/i.test(ua)
                ? tr("mobileClient")
                : "";
  return [app, os].filter(Boolean).join(" · ") || tr("unknownClient");
}

export function sessionActivity(unixSeconds: number, now: number): string {
  if (!unixSeconds) return tr("lastActiveTimeUnknown");
  const minutes = Math.floor((now / 1000 - unixSeconds) / 60);
  if (minutes < 1) return tr("activeJustNow");
  if (minutes < 60) return tr("activeMinAgo", minutes);
  if (minutes < 1440) return tr("activeHAgo", Math.floor(minutes / 60));
  return tr("activeDAgo", Math.floor(minutes / 1440));
}
