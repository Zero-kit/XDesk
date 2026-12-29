// Keep settings and session credentials usable for this window if storage is blocked.
const unpersisted = new Map<string, string | null>();

export function readBrowserStorage(key: string): string | null {
  if (unpersisted.has(key)) return unpersisted.get(key) ?? null;
  try {
    return localStorage.getItem(key);
  } catch {
    return null;
  }
}

export function writeBrowserStorage(key: string, value: string | null) {
  try {
    if (value === null) localStorage.removeItem(key);
    else localStorage.setItem(key, value);
    unpersisted.delete(key);
  } catch {
    unpersisted.set(key, value);
  }
}
