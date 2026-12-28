export interface WinServiceStatus {
  supported: boolean;
  installed: boolean;
  running: boolean;
}

// A running service can be waiting for an interactive session, or its worker
// may be unable to sign in. Only the server can confirm this device is online.
export function hostStatus(allowed: boolean, running: boolean | null, online: boolean | null) {
  if (!allowed) return "paused";
  if (running === false) return "stopped";
  if (online === false) return "offline";
  return running && online ? "online" : "unknown";
}

export type HostStatus = ReturnType<typeof hostStatus>;
