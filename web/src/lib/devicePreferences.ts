const key = "xdesk.device-preferences";
export const devicePreferencesEvent = "xdesk:device-preferences";

type DevicePreference = { favorite?: boolean; connectedAt?: number };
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
  const preferences = devicePreferences();
  const next = { ...preferences, [id]: { ...preferences[id], ...update } };
  try {
    localStorage.setItem(key, JSON.stringify(next));
    window.dispatchEvent(new Event(devicePreferencesEvent));
  } catch {
    // Keep the controls usable when storage is unavailable.
  }
  return next;
}
