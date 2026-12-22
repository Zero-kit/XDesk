export interface DisplayMode {
  width: number;
  height: number;
  refresh_rate: number;
}

export interface RemoteDisplay {
  name_en?: string;
  id: number;
  name: string;
  width: number;
  height: number;
  refresh_rate: number;
  is_main: boolean;
  is_virtual: boolean;
  managed?: boolean;
  removable?: boolean;
  modes?: DisplayMode[];
}

export type DisplayEvent =
  | { type: "snapshot"; displays: RemoteDisplay[]; activeId: number | null }
  | { type: "operationDone"; id: string };

export function readDisplayEvent(packet: {
  type: string;
  displays?: RemoteDisplay[] | null;
  active_id?: number;
  id?: string;
}): DisplayEvent | undefined {
  if (packet.type === "displays.list" && (Array.isArray(packet.displays) || packet.displays === null)) {
    const displays = packet.displays ?? [];
    const id = packet.active_id;
    return { type: "snapshot", displays, activeId: displays.some(display => display?.id === id) ? id ?? null : null };
  }
  if (packet.type === "display.operation_done" && typeof packet.id === "string" && packet.id) {
    return { type: "operationDone", id: packet.id };
  }
}
