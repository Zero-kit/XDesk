export interface MacPermissions {
  supported: boolean;
  screen_recording: boolean;
  accessibility: boolean;
}

export interface WinServiceStatus {
  supported: boolean;
  installed: boolean;
  running: boolean;
}

// A running service can be waiting for an interactive session, or its worker
// may be unable to sign in. Only the server can confirm this device is online.
export function hostStatus(allowed: boolean, running: boolean | null, online: boolean | null, permissions?: MacPermissions | null) {
  if (!allowed) return "paused";
  if (running === false) return "stopped";
  if (online === false) return "offline";
  if (!running || !online || permissions === null) return "unknown";
  if (permissions && (!permissions.screen_recording || !permissions.accessibility)) return "permissionPending";
  return "online";
}

export type HostStatus = ReturnType<typeof hostStatus>;

export const hostLabels = {
  online: "hostRunning", offline: "hostOffline", unknown: "hostStatusUnknown",
  stopped: "hostStopped", paused: "incomingConnectionsPaused", permissionPending: "hostPermissionsRequired",
} as const satisfies Record<HostStatus, string>;
