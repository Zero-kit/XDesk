import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { Device, fetchDevicePreview } from "../lib/api";
import { ClientMode } from "../lib/platform";

export function useDevicePreviews(
  devices: Device[],
  mode: ClientMode,
  localDeviceId: string,
) {
  const [previews, setPreviews] = useState<Record<string, string>>({});
  const [refreshingPreviewId, setRefreshingPreviewId] = useState<string | null>(null);
  const previewsRef = useRef<Record<string, string>>({});
  previewsRef.current = previews;
  const cardElsRef = useRef<Map<string, HTMLElement>>(new Map());
  const visibleIdsRef = useRef<Set<string>>(new Set());
  const previewableSetRef = useRef<Set<string>>(new Set());

  const loadPreview = useCallback(async (id: string, force = false) => {
    if (force) setRefreshingPreviewId(id);
    const nextUrl = await fetchDevicePreview(id, force);
    if (force) setRefreshingPreviewId((cur) => (cur === id ? null : cur));
    if (!nextUrl) return;
    setPreviews((prev) => {
      const old = prev[id];
      if (old && old !== nextUrl) URL.revokeObjectURL(old);
      return { ...prev, [id]: nextUrl };
    });
  }, []);

  const registerCardEl = useCallback((id: string, el: HTMLElement | null) => {
    if (el) cardElsRef.current.set(id, el);
    else cardElsRef.current.delete(id);
  }, []);

  const previewableIds = useMemo(
    () =>
      devices
        .filter((d) => d.online && d.allow_remote_control && !(mode === "desktop" && d.id === localDeviceId))
        .map((d) => d.id),
    [devices, mode, localDeviceId],
  );
  const onlinePreviewKey = previewableIds.join(",");
  previewableSetRef.current = new Set(previewableIds);

  useEffect(() => {
    const ids = onlinePreviewKey ? onlinePreviewKey.split(",") : [];
    if (ids.length === 0) {
      visibleIdsRef.current.clear();
      return;
    }
    const idSet = new Set(ids);
    for (const k of Array.from(visibleIdsRef.current)) {
      if (!idSet.has(k)) visibleIdsRef.current.delete(k);
    }

    const fetchVisible = () => {
      if (document.visibilityState !== "visible") return;
      const targets = visibleIdsRef.current.size > 0 ? Array.from(visibleIdsRef.current) : [];
      targets.forEach((id) => {
        if (previewableSetRef.current.has(id)) void loadPreview(id, false);
      });
    };

    let observer: IntersectionObserver | null = null;
    if (typeof IntersectionObserver !== "undefined") {
      observer = new IntersectionObserver(
        (entries) => {
          for (const entry of entries) {
            const id = (entry.target as HTMLElement).dataset.previewId;
            if (!id) continue;
            if (entry.isIntersecting) {
              const wasVisible = visibleIdsRef.current.has(id);
              visibleIdsRef.current.add(id);
              if (!wasVisible && document.visibilityState === "visible" && previewableSetRef.current.has(id)) {
                void loadPreview(id, false);
              }
            } else {
              visibleIdsRef.current.delete(id);
            }
          }
        },
        { rootMargin: "120px" },
      );
      ids.forEach((id) => {
        const el = cardElsRef.current.get(id);
        if (el) observer?.observe(el);
      });
    } else {
      ids.forEach((id) => visibleIdsRef.current.add(id));
      fetchVisible();
    }

    const onVisibility = () => {
      if (document.visibilityState === "visible") fetchVisible();
    };
    document.addEventListener("visibilitychange", onVisibility);
    const timer = window.setInterval(fetchVisible, 22_000);
    return () => {
      observer?.disconnect();
      document.removeEventListener("visibilitychange", onVisibility);
      window.clearInterval(timer);
    };
  }, [onlinePreviewKey, loadPreview]);

  useEffect(() => {
    return () => {
      Object.values(previewsRef.current).forEach((u) => URL.revokeObjectURL(u));
    };
  }, []);

  return { previews, refreshingPreviewId, loadPreview, registerCardEl };
}
