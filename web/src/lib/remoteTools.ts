import type { Device } from "./api.ts";
import { isMobileOs } from "./deviceOs.ts";
import type { QuickTool } from "./toolWindow.ts";

type HostTools = Pick<Device, "os" | "files_available" | "terminal_available">;
export type RemoteTools = Record<QuickTool, boolean>;

// Older hosts omit both hints. Keep their existing actions and let the host
// enforce policy. A reported denial must also hide shortcuts and drag targets.
export function remoteTools(device: HostTools | undefined, restricted = false): RemoteTools {
  const desktop = !!device && !restricted && !isMobileOs(device.os);
  return {
    files: desktop && device.files_available !== false,
    terminal: desktop && device.terminal_available !== false,
  };
}

// Detect browser support without requesting any device permissions.
export function canCaptureMicrophone() {
  return typeof navigator !== "undefined" && typeof navigator.mediaDevices?.getUserMedia === "function" &&
    typeof AudioContext === "function" && typeof AudioWorkletNode === "function";
}
