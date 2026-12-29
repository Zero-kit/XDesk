import type { ControllerPreferences, QualityPreset } from "./prefs";
import { QUALITY_KBPS } from "./product.ts";

// Decimal MB per hour at a sustained video rate. Excludes audio and transport overhead.
export function hourlyVideoMB(kbps: number): number {
  return Math.round(kbps * 3600 / 8000);
}

export function getTargetBitrateKbps(quality: QualityPreset, isRelay: boolean, videoLimitKbps = 0): number {
  const preset = QUALITY_KBPS[quality][isRelay ? "relay" : "direct"];
  return videoLimitKbps > 0 ? Math.min(preset, Math.max(1200, Math.round(videoLimitKbps))) : preset;
}

// Derive the selection from effective settings. Account sync and manual edits
// must never leave a stale preset name on screen.
type VideoProfile = Pick<ControllerPreferences,
  "quality" | "fpsCap" | "chroma" | "videoLimitKbps" | "abrEnabled" | "codec" | "hdr10">;
const automatic = { abrEnabled: true, codec: "auto", hdr10: false } as const;
export const videoProfiles = {
  office: { ...automatic, quality: "balanced", fpsCap: 60, chroma: "444", videoLimitKbps: 0 },
  gaming: { ...automatic, quality: "original", fpsCap: 120, chroma: "420", videoLimitKbps: 0 },
  limited: { ...automatic, quality: "eco", fpsCap: 30, chroma: "420", videoLimitKbps: 2000 },
} as const satisfies Record<string, VideoProfile>;

export function selectedVideoProfile(prefs: ControllerPreferences) {
  return (Object.keys(videoProfiles) as (keyof typeof videoProfiles)[]).find(id =>
    (Object.keys(videoProfiles[id]) as (keyof VideoProfile)[]).every(key => prefs[key] === videoProfiles[id][key]));
}
