import { useRef, useState } from "react";
import { useIsomorphicLayoutEffect } from "./useIsomorphicLayoutEffect";

export function useSubmitLock() {
  const active = useRef<AbortController | null>(null);
  const [pending, setPending] = useState(false);

  useIsomorphicLayoutEffect(() => () => {
    active.current?.abort();
    active.current = null;
  }, []);

  async function run(submit: (signal: AbortSignal) => Promise<void>) {
    if (active.current) return;
    const controller = new AbortController();
    active.current = controller;
    setPending(true);
    try {
      await submit(controller.signal);
    } finally {
      if (active.current === controller) {
        active.current = null;
        setPending(false);
      }
    }
  }

  return { pending, run };
}
