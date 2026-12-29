import { readBrowserStorage, writeBrowserStorage } from "./browserStorage.ts";
export type ThemeMode = "light" | "dark" | "system";

const THEME_KEY = "xdesk_theme_mode";

export function getSavedTheme(): ThemeMode {
  const val = readBrowserStorage(THEME_KEY);
  if (val === "light" || val === "dark" || val === "system") return val;
  return "system";
}

export function applyTheme(mode: ThemeMode, persist = true): void {
  if (persist) writeBrowserStorage(THEME_KEY, mode);
  const root = document.documentElement;
  if (mode === "dark") {
    root.classList.add("dark");
  } else if (mode === "light") {
    root.classList.remove("dark");
  } else {
    const prefersDark =
      typeof window !== "undefined" &&
      window.matchMedia &&
      window.matchMedia("(prefers-color-scheme: dark)").matches;
    root.classList.toggle("dark", prefersDark);
  }
}
