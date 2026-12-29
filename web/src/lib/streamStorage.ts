export function readStreamSetting(key: string): string | null {
  try {
    return localStorage.getItem(key);
  } catch {
    return null;
  }
}

export function writeStreamSetting(key: string, value: string) {
  try {
    localStorage.setItem(key, value);
  } catch {
    // The controls keep their current state when storage is unavailable.
  }
}
