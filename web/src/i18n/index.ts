import { catalog } from "./catalog.ts";

export type Language = "system" | "zh-CN" | "en-US";
export type Locale = Exclude<Language, "system">;
export type MessageKey = keyof typeof catalog;
const storageKey = "xdesk_language";
const listeners = new Set<() => void>();

function readPreference(): Language {
  try {
    const saved = window.localStorage.getItem(storageKey);
    if (saved === "zh-CN" || saved === "en-US" || saved === "system") return saved;
  } catch {
    // Storage may be disabled in a private window.
  }
  return "system";
}

export function resolveLocale(choice: Language, system: string): Locale {
  if (choice !== "system") return choice;
  return !system || /^zh(?:[-_]|$)/i.test(system) ? "zh-CN" : "en-US";
}

let choice: Language = typeof window === "undefined" ? "system" : readPreference();
const detected = () => typeof window === "undefined" ? "" : window.navigator.language;
let current = resolveLocale(choice, detected());
let useLocalPreference = true;

export const locale = () => current;
export const languagePreference = () => choice;
export const languageSnapshot = () => choice + "/" + current;

function apply(next: Language) {
  choice = next;
  current = resolveLocale(choice, detected());
  document.documentElement.lang = current;
  for (const notify of listeners) notify();
}

export function setLanguage(next: Language, persist = true) {
  useLocalPreference = persist;
  try {
    if (persist) window.localStorage.setItem(storageKey, next);
  } catch {
    // Still apply the change to this window.
  }
  apply(next);
}

export function restoreLocalLanguage() {
  useLocalPreference = true;
  apply(readPreference());
}

export function subscribeLanguage(notify: () => void) {
  listeners.add(notify);
  return () => { listeners.delete(notify); };
}

if (typeof window !== "undefined" && typeof document !== "undefined") {
  apply(choice);
  window.addEventListener("languagechange", () => apply(choice));
  window.addEventListener("storage", (event) => {
    if (useLocalPreference && (event.key === storageKey || event.key === null)) apply(readPreference());
  });
}

export function translate(language: Locale, key: MessageKey, ...args: unknown[]): string {
  const text = catalog[key][language === "zh-CN" ? 0 : 1];
  return text.replace(/\{(\d+)\}/g, (_, index) => String(args[Number(index)]));
}

export function tr(key: MessageKey, ...args: unknown[]): string {
  return translate(current, key, ...args);
}

export function powerLabel(action: string): string {
  switch (action) {
    case "lock":
    case "sleep":
    case "restart":
      return tr(action);
    case "shutdown":
      return tr("shutDown");
    default:
      return action;
  }
}
