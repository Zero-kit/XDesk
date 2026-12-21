const names = new Map([
  ["darwin", "macOS"], ["macos", "macOS"], ["mac os x", "macOS"], ["mac", "macOS"],
  ["win32", "Windows"], ["windows", "Windows"], ["linux", "Linux"],
  ["android", "Android"], ["ios", "iOS"], ["iphone", "iPhone"], ["ipad", "iPad"],
]);

export function formatOsName(os = "") {
  return names.get(os.trim().toLowerCase()) ?? os.trim();
}

export function isMobileOs(os = "") {
  return /android|ios|iphone|ipad/i.test(os);
}
