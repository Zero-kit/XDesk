import type { ControllerPreferences } from "./prefs.ts";

export interface DesktopInfo {
  hostname: string;
  os: string;
  arch: string;
}

// Match the Go host's GOARCH names even when hosting is disabled.
export function desktopArch(arch = "") {
  const value = arch.toLowerCase();
  return value === "x86_64" ? "amd64" : value === "aarch64" ? "arm64" : value === "x86" ? "386" : value;
}

export function desktopPlatform(info: DesktopInfo) {
  return [info.os, desktopArch(info.arch)].filter(Boolean).join(" ");
}

const names = new Map([
  ["darwin", "macOS"], ["macos", "macOS"], ["mac os x", "macOS"], ["mac", "macOS"],
  ["win32", "Windows"], ["windows", "Windows"], ["linux", "Linux"],
  ["android", "Android"], ["ios", "iOS"], ["iphone", "iPhone"], ["ipad", "iPad"],
]);

export function formatOsName(os = "") {
  const value = os.trim();
  const platform = value.replace(/\s+(amd64|arm64|386|arm|riscv64)$/i, "");
  return names.get(platform.toLowerCase()) ?? value;
}

export function isMobileOs(os = "") {
  return /android|ios|iphone|ipad/i.test(os);
}

export function isMacOs(os = "") {
  return /mac|darwin/i.test(os);
}

export function shouldSwapCmdCtrl(
  preference: ControllerPreferences["cmdCtrlSwap"],
  localApple: boolean,
  remoteOs?: string,
) {
  return preference === "on" || (preference === "auto" && localApple !== isMacOs(remoteOs));
}
