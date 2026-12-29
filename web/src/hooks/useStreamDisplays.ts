import { useEffect, useRef, useState } from "react";
import { tr } from "../i18n/index.ts";
import type { Device } from "../lib/api";
import type { DisplayEvent, DisplayMode, RemoteDisplay } from "../lib/displayProtocol";
import { finishDisplayDetach, openDisplayWindow, type StreamOptions } from "../lib/displayWindows";
import { invokeTauriStrict, type ClientMode } from "../lib/platform";
import type { ConnState } from "./useStreamConnection";
import { useIsomorphicLayoutEffect } from "./useIsomorphicLayoutEffect";

interface StreamDisplaysOptions {
  connState: ConnState;
  mode: ClientMode;
  device: Pick<Device, "id" | "name" | "os">;
  options: StreamOptions;
  viewOnly: boolean;
  sendCtrl: (message: string) => boolean;
  sendInitialExtension?: (message: string) => boolean;
  showToast: (message: string) => void;
  onDisconnect: () => void;
}

export function useStreamDisplays({ connState, mode, device, options, viewOnly, sendCtrl, sendInitialExtension, showToast, onDisconnect }: StreamDisplaysOptions) {
  const [{ displays, activeId: activeDisplayId }, setSnapshot] = useState<{
    displays: RemoteDisplay[];
    activeId: number | null;
  }>({ displays: [], activeId: null });
  const [stoppedDisplays, setStoppedDisplays] = useState<Set<number>>(() => new Set());
  const [detachedDisplays, setDetachedDisplays] = useState<Set<number>>(() => new Set());
  const hiddenDisplays = new Set([...stoppedDisplays, ...detachedDisplays]);
  const pendingDock = useRef(new Map<string, number>());
  const dockChannel = useRef<BroadcastChannel | null>(null);
  const dockGeneration = useRef(0);
  const windowScope = useRef<AbortController>();
  useIsomorphicLayoutEffect(() => {
    const scope = new AbortController();
    windowScope.current = scope;
    return () => {
      scope.abort();
      pendingDock.current.clear();
    };
  }, [device.id]);
  const selectDisplay = (id: number) => sendCtrl(JSON.stringify({ type: "display.select", display_id: id }));
  const resumeDisplay = (id: number) => {
    if (id !== activeDisplayId && !selectDisplay(id)) return false;
    setStoppedDisplays(prev => {
      const next = new Set(prev);
      next.delete(id);
      return next;
    });
    setDetachedDisplays(prev => {
      const next = new Set(prev); next.delete(id); return next;
    });
    return true;
  };
  const stopViewing = (id: number, temporary = false) => {
    const fallback = displays.find(d => d.is_main && d.id !== id && !hiddenDisplays.has(d.id)) ??
      displays.find(d => d.id !== id && !hiddenDisplays.has(d.id));
    if (!fallback) return;
    if (id === activeDisplayId && !selectDisplay(fallback.id)) return;
    (temporary ? setDetachedDisplays : setStoppedDisplays)(prev => new Set(prev).add(id));
  };
  const stopLatestViewing = useRef(stopViewing);
  useIsomorphicLayoutEffect(() => { stopLatestViewing.current = stopViewing; });
  const dockReceiver = useRef<(token: string, id: number) => void>(() => {});
  dockReceiver.current = (token, id) => {
    if (pendingDock.current.get(token) !== id || !displays.some(d => d.id === id)) return;
    if (!resumeDisplay(id)) return;
    pendingDock.current.delete(token);
    dockChannel.current?.postMessage({ type: "returned", token, id });
  };
  const onDisconnectRef = useRef(onDisconnect);
  onDisconnectRef.current = onDisconnect;
  useEffect(() => {
    if (typeof BroadcastChannel === "undefined") return;
    const generation = ++dockGeneration.current;
    const channel = new BroadcastChannel(`xdesk-display-${device.id}`);
    dockChannel.current = channel;
    channel.onmessage = ({data}) => {
      if (!data || typeof data.token !== "string" || !Number.isInteger(data.id)) return;
      if (data.type === "closed") {
        if (finishDisplayDetach(pendingDock.current, data.token, data.id)) {
          setDetachedDisplays(prev => { const next = new Set(prev); next.delete(data.id); return next; });
        }
      } else if (data.type === "return") dockReceiver.current(data.token, data.id);
      else if (data.type === "returned" && data.token === options.dockToken && data.id === options.display) onDisconnectRef.current();
    };
    const notifyClosed = () => {
      if (options.dockToken && options.display != null)
        channel.postMessage({ type: "closed", token: options.dockToken, id: options.display });
    };
    window.addEventListener("pagehide", notifyClosed);
    return () => {
      window.removeEventListener("pagehide", notifyClosed);
      dockChannel.current = null;
      // React StrictMode immediately reopens the channel in development.
      // Confirm an actual unmount before notifying the parent.
      window.setTimeout(() => {
        if (dockGeneration.current === generation) notifyClosed();
        channel.close();
      }, 0);
    };
  }, [device.id, options.dockToken, options.display]);
  const returnDisplay = async (requireDrop: boolean) => {
    if (options.display == null || !displays.some(d => d.id === options.display)) return;
    const signal = windowScope.current?.signal;
    if (options.parentHwnd && mode === "desktop") {
      try {
        const returned = await invokeTauriStrict<boolean>("return_native_display", {
          deviceId: device.id, displayId: options.display, parentHwnd: options.parentHwnd, requireDrop,
        });
        if (returned && !signal?.aborted) onDisconnect();
      } catch (error) { if (!signal?.aborted) showToast(String(error)); }
    } else if (!requireDrop && options.nativeDock) {
      onDisconnect();
    } else if (!requireDrop && options.dockToken) {
      dockChannel.current?.postMessage({ type: "return", token: options.dockToken, id: options.display });
    }
  };
  const initialDisplayAppliedRef = useRef(false);
  const rememberedDisplay = useRef<number | null>(null);
  const restoringDisplay = useRef<{ id: number } | null>(null);
  const restoreTimer = useRef<number>();
  const extensionRequested = useRef(false);
  const displayOperation = useRef<{ id: string; timer: number } | null>(null);
  const nextDisplayOperation = useRef(0);
  const [displayBusy, setDisplayBusy] = useState("");
  const finishDisplayOperation = (id?: string) => {
    const pending = displayOperation.current;
    if (!pending || (id && pending.id !== id)) return;
    window.clearTimeout(pending.timer);
    displayOperation.current = null;
    setDisplayBusy("");
  };
  const sendDisplayOperation = (type: "display.extend" | "display.mode" | "display.remove", fields: object, send = sendCtrl) => {
    if (displayOperation.current) return false;
    const id = String(++nextDisplayOperation.current);
    if (!send(JSON.stringify({ type, id, ...fields }))) return false;
    displayOperation.current = { id, timer: window.setTimeout(() => finishDisplayOperation(id), 45000) };
    setDisplayBusy(tr(type === "display.extend" ? "displayCreateBusy" : type === "display.mode" ? "displayModeBusy" : "displayRemoveBusy"));
    return true;
  };
  const clearDisplayRestore = () => {
    window.clearTimeout(restoreTimer.current);
    restoringDisplay.current = null;
  };
  useIsomorphicLayoutEffect(() => {
    initialDisplayAppliedRef.current = false;
    extensionRequested.current = false;
    return clearDisplayRestore;
  }, [device.id, options.display, options.extend]);
  useEffect(() => () => window.clearTimeout(displayOperation.current?.timer), []);

  const requestExtension = (requested?: DisplayMode, send?: (message: string) => boolean) => {
    const windows = /^(win32|windows)/i.test(device.os ?? "");
    return sendDisplayOperation("display.extend", windows ? { add_display: true, ...requested } : {
      width: Math.round(innerWidth * devicePixelRatio),
      height: Math.round(innerHeight * devicePixelRatio),
    }, send);
  };

  useEffect(() => {
    if (connState !== "connected") {
      initialDisplayAppliedRef.current = false;
      clearDisplayRestore();
      return;
    }
    if (initialDisplayAppliedRef.current || displays.length === 0) return;
    if (options.extend && !extensionRequested.current) {
      if (!sendInitialExtension) return;
      extensionRequested.current = initialDisplayAppliedRef.current = requestExtension(undefined, sendInitialExtension);
      return;
    }
    const target = options.display ?? rememberedDisplay.current;
    if (target == null || !displays.some(d => d.id === target)) {
      initialDisplayAppliedRef.current = true;
      rememberedDisplay.current = activeDisplayId;
      if (options.display != null) showToast(tr("displayDisconnected"));
      return;
    }
    if (activeDisplayId === target) {
      initialDisplayAppliedRef.current = true;
    } else if (selectDisplay(target)) {
      const pending = { id: target };
      restoringDisplay.current = pending;
      initialDisplayAppliedRef.current = true;
      restoreTimer.current = window.setTimeout(() => {
        if (restoringDisplay.current === pending) clearDisplayRestore();
      }, 2500);
    }
  }, [connState, displays, activeDisplayId, sendInitialExtension, sendCtrl, device.id, device.os, options.display, options.extend]);

  const handleOpenDisplayWindow = (displayId: number) => {
    const dockToken = crypto.randomUUID?.() ?? Math.random().toString(36).slice(2);
    const signal = windowScope.current?.signal;
    pendingDock.current.set(dockToken, displayId);
    void openDisplayWindow(mode, device, { display: displayId, secondary: true, viewOnly, dockToken })
      .then(() => {
        if (!signal?.aborted && pendingDock.current.has(dockToken)) stopLatestViewing.current(displayId, true);
      })
      .catch(e => {
        pendingDock.current.delete(dockToken);
        if (!signal?.aborted) showToast(String(e));
      });
  };

  const onDisplayEvent = (event: DisplayEvent) => {
    if (event.type === "operationDone") {
      finishDisplayOperation(event.id);
      return;
    }
    setSnapshot(event);
    if (restoringDisplay.current?.id === event.activeId) clearDisplayRestore();
    if (initialDisplayAppliedRef.current && restoringDisplay.current == null && event.activeId != null) {
      rememberedDisplay.current = event.activeId;
    }
    const available = new Set(event.displays.map(display => display.id));
    const prune = (hidden: Set<number>) => {
      const current = new Set([...hidden].filter(id => available.has(id)));
      return current.size === hidden.size ? hidden : current;
    };
    setStoppedDisplays(prune);
    setDetachedDisplays(prune);
  };

  const resetDisplays = () => {
    initialDisplayAppliedRef.current = false;
    clearDisplayRestore();
    setSnapshot({ displays: [], activeId: null });
    finishDisplayOperation();
  };

  const onDisplayDrop = (data: string) => {
    try {
      const { token, id } = JSON.parse(data);
      if (typeof token === "string" && Number.isInteger(id)) dockReceiver.current(token, id);
    } catch { /* Ignore other applications' drag data. */ }
  };

  return {
    displays, activeDisplayId, hiddenDisplays, displayBusy,
    displayOperationPending: () => displayOperation.current !== null,
    resetDisplays, onDisplayEvent, requestExtension, selectDisplay, resumeDisplay, stopViewing,
    returnDisplay, handleOpenDisplayWindow, onDisplayDrop,
    removeDisplay: (id: number) => sendDisplayOperation("display.remove", { display_id: id }),
    changeDisplayMode: (id: number, width: number, height: number, refresh_rate: number) =>
      sendDisplayOperation("display.mode", { display_id: id, width, height, refresh_rate }),
  };
}
