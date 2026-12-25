import type { ControllerPreferences, DeviceStreamPreferences } from "./prefs.ts";
import { accountDeviceFields, accountSyncActive, updateAccountSync, type PreferenceFields } from "./accountSync.ts";

export const devicePreferencesEvent = "xdesk:device-preferences";

type DevicePreference = { favorite?: boolean; connectedAt?: number; stream?: Partial<DeviceStreamPreferences> };
type Preferences = Record<string, DevicePreference>;

export const deviceStreamFields = {
  quality: "stream_quality", fpsCap: "stream_fps_cap", chroma: "stream_chroma", smartMouseMode: "stream_smart_mouse",
} as const;

export function devicePatch(update: DevicePreference): PreferenceFields {
  const patch: PreferenceFields = {};
  if (update.favorite !== undefined) patch.favorite = update.favorite;
  if (update.connectedAt !== undefined) patch.last_connected_at = update.connectedAt;
  for (const key of Object.keys(deviceStreamFields) as (keyof DeviceStreamPreferences)[]) {
    const value = update.stream?.[key];
    if (value !== undefined) patch[deviceStreamFields[key]] = value;
  }
  return patch;
}

export function devicePreferences(): Preferences {
  return Object.fromEntries(Object.entries(accountDeviceFields()).map(([id, row]) => {
    const stream = Object.fromEntries(Object.entries(deviceStreamFields)
      .map(([key, field]) => [key, row[field]])
      .filter(([, value]) => value != null)) as Partial<DeviceStreamPreferences>;
    return [id, { favorite: row.favorite === true, connectedAt: Number(row.last_connected_at ?? 0), stream }];
  }));
}

export function updateDevicePreference(id: string, update: DevicePreference) {
  if (id && accountSyncActive()) updateAccountSync(devicePatch(update), id);
  return devicePreferences();
}

export function preferencesForDevice(id: string, defaults: ControllerPreferences): ControllerPreferences {
  const saved = devicePreferences();
  const stream = Object.hasOwn(saved, id) ? saved[id]?.stream : undefined;
  if (!stream) return defaults;
  const { quality, fpsCap, chroma, smartMouseMode } = stream;
  return {
    ...defaults,
    quality: quality === "eco" || quality === "balanced" || quality === "original" ? quality : defaults.quality,
    fpsCap: fpsCap === 60 || fpsCap === 120 || fpsCap === 144 ? fpsCap : defaults.fpsCap,
    chroma: chroma === "420" || chroma === "444" ? chroma : defaults.chroma,
    smartMouseMode: smartMouseMode === "auto" || smartMouseMode === "relative" || smartMouseMode === "absolute"
      ? smartMouseMode : defaults.smartMouseMode,
  };
}
