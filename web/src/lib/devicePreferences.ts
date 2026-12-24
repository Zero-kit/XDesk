import type { ControllerPreferences, DeviceStreamPreferences } from "./prefs.ts";

const key = "xdesk.device-preferences";
export const devicePreferencesEvent = "xdesk:device-preferences";

type DevicePreference = { favorite?: boolean; connectedAt?: number; stream?: Partial<DeviceStreamPreferences> };
type Preferences = Record<string, DevicePreference>;

export function devicePreferences(): Preferences {
  try {
    const stored = JSON.parse(localStorage.getItem(key) ?? "{}");
    return stored && typeof stored === "object" && !Array.isArray(stored) ? stored : {};
  } catch {
    return {};
  }
}

export function updateDevicePreference(id: string, update: DevicePreference) {
  if (!id) return devicePreferences();
  const preferences = devicePreferences();
  const previous = Object.hasOwn(preferences, id) ? preferences[id] : undefined;
  const next = { ...preferences, [id]: { ...previous, ...update,
    ...(update.stream ? { stream: { ...previous?.stream, ...update.stream } } : {}),
  } };
  try {
    localStorage.setItem(key, JSON.stringify(next));
    window.dispatchEvent(new Event(devicePreferencesEvent));
  } catch {
    // Keep the controls usable when storage is unavailable.
  }
  return next;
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
