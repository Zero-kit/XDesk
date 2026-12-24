import { tr } from "../i18n/index.ts";
import { DESKTOP_HOST } from "./product.ts";

export type QualityPreset = "eco" | "balanced" | "original";
const QUALITY_ORDER: readonly QualityPreset[] = ["eco", "balanced", "original"];
const QUALITY_LABEL: Record<QualityPreset, string> = {
  get eco() { return tr("dataSaver"); },
  get balanced() { return tr("balanced"); },
  get original() { return tr("original"); },
};
export const QUALITY_OPTIONS: { value: QualityPreset; label: string }[] = QUALITY_ORDER.map(
  (value) => ({ value, get label() { return QUALITY_LABEL[value]; } }),
);
type FpsCap = 60 | 120 | 144;
type CodecPref = "auto" | "av1" | "h265" | "h264";
type ChromaMode = "420" | "444";
export type SmartMouseMode = "auto" | "relative" | "absolute";
type ClipboardSyncMode = "text_only" | "text_image" | "off";
type WebClipboardMode = "auto_focus" | "manual_only" | "off";
type CmdCtrlSwapMode = "auto" | "on" | "off";
type TransportPref = "auto" | "turn" | "ws-relay";

export interface ControllerPreferences {
  transportMode: TransportPref;
  quality: QualityPreset;
  abrEnabled: boolean;
  fpsCap: FpsCap;
  codec: CodecPref;
  chroma: ChromaMode;
  // Pointer & keyboard settings
  smartMouseMode: SmartMouseMode;
  pollingAggregationMs: 2 | 3 | 4;
  unadjustedMovement: boolean;
  keyboardLock: boolean;
  cmdCtrlSwap: CmdCtrlSwapMode;
  // Audio & Clipboard
  defaultAudioOn: boolean;
  desktopClipboardMode: ClipboardSyncMode;
  webClipboardMode: WebClipboardMode;
}

export type DeviceStreamPreferences = Pick<ControllerPreferences, "quality" | "fpsCap" | "chroma" | "smartMouseMode">;

type VirtualDisplayRes = "1920x1080" | "2560x1440" | "3840x2160" | "3440x1440";

export interface ForwardSettings {
  enabled: boolean;
  addresses: string;
  cidrs: string;
  ports: string;
}

export interface LocalHostConfig {
  allow_remote_control: boolean;
  show_host_sessions: boolean;
  auto_start: boolean;
  allow_terminal: boolean;
  port_forward: ForwardSettings;
  port_forward_revision?: number;
  launchers: { name: string; kind: "app" | "steam"; target: string; icon?: string }[];
  disable_files: boolean;
  lock_on_disconnect: boolean;
  virtual_display: boolean;
  virtual_display_hz: 60 | 120;
  virtual_display_res: VirtualDisplayRes;
  privacy_screen: boolean;
  encoder: "auto" | "native" | "nvenc" | "amf" | "qsv" | "videotoolbox";
  input_injection: "sendinput" | "virtual_hid" | "hardware_hid";
}

export const PREFS_KEY = "xdesk_controller_prefs";
const HOST_KEY = "xdesk_local_host_config";

export const DEFAULT_PREFS: ControllerPreferences = {
  transportMode: "auto",
  quality: "balanced",
  abrEnabled: true,
  fpsCap: 120,
  codec: "auto",
  chroma: "420",
  smartMouseMode: "auto",
  pollingAggregationMs: 3,
  unadjustedMovement: true,
  keyboardLock: true,
  cmdCtrlSwap: "auto",
  defaultAudioOn: true,
  desktopClipboardMode: "text_image",
  webClipboardMode: "auto_focus",
};

export const DEFAULT_HOST_CONFIG: LocalHostConfig = {
  ...DESKTOP_HOST,
  show_host_sessions: true,
  launchers: [],
  port_forward: { enabled: false, addresses: "loopback", cidrs: "", ports: "" },
};

export function loadControllerPrefs(): ControllerPreferences {
  try {
    const raw = localStorage.getItem(PREFS_KEY);
    if (!raw) return DEFAULT_PREFS;
    const prefs = { ...DEFAULT_PREFS, ...JSON.parse(raw) };
    return prefs;
  } catch {
    return DEFAULT_PREFS;
  }
}

export function saveControllerPrefs(prefs: ControllerPreferences): void {
  localStorage.setItem(PREFS_KEY, JSON.stringify(prefs));
}

export function loadLocalHostFallback(): LocalHostConfig {
  try {
    const raw = localStorage.getItem(HOST_KEY);
    if (!raw) return DEFAULT_HOST_CONFIG;
    return { ...DEFAULT_HOST_CONFIG, ...JSON.parse(raw) };
  } catch {
    return { ...DEFAULT_HOST_CONFIG, allow_terminal: false };
  }
}

export function saveLocalHostFallback(cfg: LocalHostConfig): void {
  localStorage.setItem(HOST_KEY, JSON.stringify(cfg));
}
