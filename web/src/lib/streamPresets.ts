import type { QualityPreset } from "./prefs";
import { QUALITY_KBPS } from "./product.ts";

// Decimal MB per hour at a sustained video rate. Excludes audio and transport overhead.
export function hourlyVideoMB(kbps: number): number {
  return Math.round(kbps * 3600 / 8000);
}

export function getTargetBitrateKbps(quality: QualityPreset, isRelay: boolean, videoLimitKbps = 0): number {
  const preset = QUALITY_KBPS[quality][isRelay ? "relay" : "direct"];
  return videoLimitKbps > 0 ? Math.min(preset, Math.max(1200, Math.round(videoLimitKbps))) : preset;
}
