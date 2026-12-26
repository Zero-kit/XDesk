import { useCallback, useEffect, useRef, useState } from "react";
import { fetchDevices, type Device } from "../lib/api";
import { sameRows } from "../lib/sameRows";

interface DeviceRead {
  queued: boolean;
  protectedIds: Set<string>;
  done: Promise<void>;
}

export function useDeviceList() {
  const [devices, setDevices] = useState<Device[]>([]);
  const [deviceListStatus, setStatus] = useState<"loading" | "ready" | "error">("loading");
  const active = useRef<DeviceRead>();

  // At most one GET is in flight. Preserve one trailing read when a write or
  // device change lands during a slow GET, without starving completed reads.
  const refreshDevices = useCallback(() => {
    if (active.current) {
      active.current.queued = true;
      return active.current.done;
    }
    const read: DeviceRead = { queued: false, protectedIds: new Set(), done: Promise.resolve() };
    active.current = read;
    read.done = (async () => {
      do {
        read.queued = false;
        read.protectedIds.clear();
        setStatus(status => status === "error" ? "loading" : status);
        try {
          const { devices: next } = await fetchDevices();
          if (read !== active.current) return;
          if (!Array.isArray(next)) throw new Error("Invalid device list");
          // A privacy notification may have overtaken this HTTP response.
          if (read.protectedIds.size) {
            for (const device of next) if (read.protectedIds.has(device.id)) device.privacy_active = true;
          }
          setDevices(previous => sameRows(previous, next) ? previous : next);
          setStatus("ready");
        } catch {
          if (read !== active.current) return;
          if (!read.queued) setStatus("error");
        }
      } while (read.queued);
      active.current = undefined;
    })();
    return read.done;
  }, []);

  const hidePreview = useCallback((id: string) => {
    active.current?.protectedIds.add(id);
    setDevices(list => {
      const index = list.findIndex(d => d.id === id);
      if (index < 0 || list[index].privacy_active) return list;
      const next = list.slice();
      next[index] = { ...next[index], privacy_active: true };
      return next;
    });
  }, []);

  useEffect(() => () => { active.current = undefined; }, []);
  const resetDevices = () => {
    active.current = undefined;
    setDevices([]);
    setStatus("loading");
  };
  return { devices, deviceListStatus, refreshDevices, hidePreview, resetDevices };
}
