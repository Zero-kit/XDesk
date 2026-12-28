import { useEffect, useMemo } from "react";
import { type Device, fetchDevicePreview } from "../lib/api";
import { isMobileOs } from "../lib/deviceOs";

export interface PreviewState {
  url?: string | null;
  refreshing?: boolean;
}

type Listener = (state: PreviewState) => void;
const freshFor = 20_000;
const maxCached = 48;
const maxActive = 4;

// One observer and one work queue per device wall. Completing a thumbnail
// only updates its card, not every menu and control on the page.
function createPreviewQueue() {
  const cards = new Map<string, { element: HTMLElement; notify: Listener }>();
  const visible = new Set<string>();
  const queue = new Set<string>();
  const manual = new Set<string>();
  const active = new Map<string, AbortController>();
  const cache = new Map<string, { url: string | null; time: number }>();
  let observer: IntersectionObserver | undefined;
  let timer: number | undefined;
  let live = false;

  function drop(id: string) {
    const url = cache.get(id)?.url;
    if (url) URL.revokeObjectURL(url);
    cache.delete(id);
  }

  function cancel(id: string) {
    queue.delete(id);
    manual.delete(id);
    const request = active.get(id);
    if (request) {
      active.delete(id);
      request.abort();
    }
  }

  function pruneCache(resuming = false) {
    const now = performance.now();
    for (const [id, snapshot] of cache) {
      const offscreen = !visible.has(id);
      if ((offscreen && cache.size > maxCached) || ((offscreen || resuming) && now - snapshot.time >= freshFor)) {
        drop(id);
        cards.get(id)?.notify({});
      }
    }
  }

  async function read(id: string, force: boolean) {
    const controller = new AbortController();
    active.set(id, controller);
    const timeout = window.setTimeout(() => controller.abort(), 8_000);
    const url = await fetchDevicePreview(id, force, controller.signal).catch(() => null);
    window.clearTimeout(timeout);
    if (active.get(id) !== controller) {
      if (url) URL.revokeObjectURL(url);
      return;
    }
    active.delete(id);
    drop(id);
    cache.set(id, { url, time: performance.now() });
    cards.get(id)?.notify({ url });
    pump();
  }

  function pump() {
    if (!live || document.hidden) return;
    while (active.size < maxActive) {
      const id = manual.values().next().value ?? queue.values().next().value;
      if (!id) return;
      const force = manual.delete(id);
      queue.delete(id);
      if (cards.has(id) && !active.has(id) && (force || visible.has(id))) void read(id, force);
    }
  }

  function schedule(id: string) {
    if (active.has(id) || manual.has(id)) return;
    const snapshot = cache.get(id);
    if (!snapshot || performance.now() - snapshot.time >= freshFor) queue.add(id);
  }

  function refresh(id: string) {
    const card = cards.get(id);
    if (!card || !live || document.hidden) return;
    cancel(id);
    manual.add(id);
    card.notify({ url: cache.get(id)?.url, refreshing: true });
    pump();
  }

  function poll(resuming = false) {
    pruneCache(resuming);
    if (document.hidden) return;
    for (const id of visible) schedule(id);
    pump();
  }

  function visibilityChanged() {
    window.clearInterval(timer);
    if (document.hidden || !cards.size) {
      for (const id of new Set([...active.keys(), ...manual, ...queue])) {
        cancel(id);
        cards.get(id)?.notify({ url: cache.get(id)?.url });
      }
      return;
    }
    timer = window.setInterval(poll, 22_000);
    poll(true);
  }

  function watch(id: string, element: HTMLElement, notify: Listener) {
    cards.set(id, { element, notify });
    const snapshot = cache.get(id);
    if (snapshot && performance.now() - snapshot.time >= freshFor) drop(id);
    notify({ url: cache.get(id)?.url });
    if (live) {
      if (observer) observer.observe(element);
      else {
        visible.add(id);
        schedule(id);
        pump();
      }
      if (cards.size === 1) visibilityChanged();
    }
    return () => {
      observer?.unobserve(element);
      cards.delete(id);
      visible.delete(id);
      cancel(id);
      if (!cards.size) window.clearInterval(timer);
      else pump();
    };
  }

  function start() {
    live = true;
    if (typeof IntersectionObserver !== "undefined") {
      observer = new IntersectionObserver(entries => {
        for (const entry of entries) {
          const id = (entry.target as HTMLElement).dataset.previewId;
          if (!id || cards.get(id)?.element !== entry.target) continue;
          if (entry.isIntersecting) {
            visible.add(id);
            schedule(id);
          } else if (visible.delete(id) || manual.has(id) || active.has(id)) {
            cancel(id);
            cards.get(id)?.notify({ url: cache.get(id)?.url });
          }
        }
        pruneCache();
        pump();
      }, { rootMargin: "120px" });
      for (const { element } of cards.values()) observer.observe(element);
    } else {
      for (const id of cards.keys()) visible.add(id);
    }
    document.addEventListener("visibilitychange", visibilityChanged);
    visibilityChanged();
    return () => {
      live = false;
      observer?.disconnect();
      observer = undefined;
      document.removeEventListener("visibilitychange", visibilityChanged);
      window.clearInterval(timer);
      for (const id of active.keys()) cancel(id);
      for (const id of cache.keys()) drop(id);
      visible.clear();
      queue.clear();
      manual.clear();
    };
  }

  function retain(devices: Device[]) {
    if (!cache.size) return;
    const allowed = new Set(devices.filter(d => d.online && d.allow_remote_control && d.privacy_active === false && !isMobileOs(d.os)).map(d => d.id));
    for (const id of cache.keys()) if (!allowed.has(id)) drop(id);
  }

  return { start, retain, watch, refresh };
}

export function useDevicePreviews(devices: Device[]) {
  const queue = useMemo(createPreviewQueue, []);
  useEffect(queue.start, [queue]);
  useEffect(() => queue.retain(devices), [devices, queue]);
  return queue;
}
