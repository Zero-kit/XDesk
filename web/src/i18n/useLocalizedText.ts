import { useCallback, useState } from "react";

// Keep the formatter for transient status messages so a language change can
// update them without repeating the operation that produced the message.
export function useLocalizedText() {
  const [value, store] = useState<string | (() => string)>("");
  const set = useCallback((next: string | (() => string)) => store(() => next), []);
  return [typeof value === "function" ? value() : value, set] as const;
}
