import { useCallback, useEffect, useRef, useState } from "react";
import { isTauriRuntime } from "../lib/platform";

export function useToolClose(hasPendingWork: boolean, onClose: () => void) {
  const [confirming, setConfirming] = useState(false);
  const closing = useRef(false);
  const finish = useCallback(() => {
    closing.current = true;
    onClose();
  }, [onClose]);
  const request = useCallback(() => {
    if (hasPendingWork) setConfirming(true);
    else finish();
  }, [hasPendingWork, finish]);
  const current = useRef(request);
  current.current = request;

  useEffect(() => {
    if (isTauriRuntime()) {
      if (!("__XDESK_TOOL_DEVICE_ID__" in window)) return;
      const subscription = import("@tauri-apps/api/window").then(({ getCurrentWindow }) =>
        getCurrentWindow().onCloseRequested((event) => {
          event.preventDefault();
          current.current();
        }),
      ).catch(() => undefined);
      return () => {
        void subscription.then((unlisten) => unlisten?.()).catch(() => {});
      };
    }
  }, []);

  useEffect(() => {
    if (isTauriRuntime() || !hasPendingWork) return;
    const warn = (event: BeforeUnloadEvent) => {
      if (closing.current) return;
      event.preventDefault();
      event.returnValue = true;
    };
    window.addEventListener("beforeunload", warn);
    return () => window.removeEventListener("beforeunload", warn);
  }, [hasPendingWork]);
  return { request, finish, confirming, cancel: () => setConfirming(false) };
}
