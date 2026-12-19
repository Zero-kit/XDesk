export type QualityPreset = "eco" | "balanced" | "original";
export const QUALITY_ORDER: readonly QualityPreset[] = ["eco", "balanced", "original"];
export const QUALITY_LABEL: Record<QualityPreset, string> = {
  eco: "省流",
  balanced: "均衡",
  original: "原画",
};
export const QUALITY_OPTIONS: { value: QualityPreset; label: string }[] = QUALITY_ORDER.map(
  (value) => ({ value, label: QUALITY_LABEL[value] }),
);
export type FpsCap = 60 | 120 | 144;
export type CodecPref = "auto" | "av1" | "h265" | "h264";
export type ChromaMode = "420" | "444";
export type SmartMouseMode = "auto" | "relative" | "absolute";
export type ClipboardSyncMode = "text_only" | "text_image" | "off";
export type WebClipboardMode = "auto_focus" | "manual_only" | "off";
export type CmdCtrlSwapMode = "auto" | "on" | "off";
export type TransportPref = "auto" | "turn" | "ws-relay";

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

export type VirtualDisplayRes = "1920x1080" | "2560x1440" | "3840x2160" | "3440x1440";

export interface LocalHostConfig {
  allow_remote_control: boolean;
  auto_start: boolean;
  lock_on_disconnect: boolean;
  virtual_display: boolean;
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
  allow_remote_control: true,
  auto_start: true,
  lock_on_disconnect: false,
  virtual_display: true,
  virtual_display_res: "2560x1440",
  privacy_screen: false,
  encoder: "auto",
  input_injection: "sendinput",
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
    return DEFAULT_HOST_CONFIG;
  }
}

export function saveLocalHostFallback(cfg: LocalHostConfig): void {
  localStorage.setItem(HOST_KEY, JSON.stringify(cfg));
}
