import { ControllerPreferences } from "./prefs";

export const DIRECT_BITRATE_KBPS: Record<ControllerPreferences["quality"], number> = {
  original: 35000,
  balanced: 15000,
  eco: 5000,
};

// Keep in sync with server/internal/stream/preset.go RelayBitrateCap.
export const RELAY_BITRATE_KBPS: Record<ControllerPreferences["quality"], number> = {
  original: 12000,
  balanced: 6000,
  eco: 2500,
};

export function getTargetBitrateKbps(
  quality: ControllerPreferences["quality"],
  isRelay: boolean,
): number {
  return isRelay ? RELAY_BITRATE_KBPS[quality] : DIRECT_BITRATE_KBPS[quality];
}

export const ABR_THRESHOLDS = {
  badPacketLossPct: 2.5,
  badRttMs: 140,
  goodPacketLossPct: 0.5,
  goodRttMs: 70,
  downgradeStreak: 2,
  upgradeStreak: 12,
  downgradeCooldownMs: 12_000,
  upgradeCooldownMs: 25_000,
} as const;
