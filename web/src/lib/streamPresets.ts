import type { QualityPreset } from "./prefs";
import { QUALITY_KBPS } from "./product.ts";

export function getTargetBitrateKbps(quality: QualityPreset, isRelay: boolean): number {
  return QUALITY_KBPS[quality][isRelay ? "relay" : "direct"];
}
