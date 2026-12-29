import type { MessageKey } from "../i18n/index.ts";

export type NextStep = "streamOfflineHelp" | "streamPermissionHelp" | "streamNetworkHelp" |
  "streamAccountHelp" | "streamEndedHelp" | "video";

export type SetConnectionError = (message: string, nextStep?: NextStep) => void;

interface SignalFailure {
  message: MessageKey;
  nextStep: NextStep;
  retry: boolean;
}

// Match the stable codes sent by the Go hub, independent of UI language.
// Only a temporary absence gets an automatic retry. Access changes and a
// deliberate disconnect require a new action by the user.
export function signalFailure(code?: string): SignalFailure {
  switch (code) {
    case "target_offline":
    case "device_offline":
      return { message: "targetDeviceIsOffline", nextStep: "streamOfflineHelp", retry: true };
    case "host_remote_control_disabled":
      return { message: "targetAccessDenied", nextStep: "streamPermissionHelp", retry: false };
    case "host.disconnect":
      return { message: "hostSessionEnded", nextStep: "streamEndedHelp", retry: false };
    case "device_not_found":
      return { message: "deviceNotFound", nextStep: "streamAccountHelp", retry: false };
    case "forbidden":
    case "unauthorized":
      return { message: code === "forbidden" ? "denied" : "signInRequired", nextStep: "streamAccountHelp", retry: false };
    default:
      return { message: "connectionFailed", nextStep: "streamNetworkHelp", retry: false };
  }
}
