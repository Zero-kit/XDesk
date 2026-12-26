import type { Device } from "../../lib/api.ts";
import { formatOsName } from "../../lib/deviceOs.ts";

export function deviceSearchText(device: Device): string {
  return [device.name, device.id, device.group_name, device.notes, device.os, formatOsName(device.os), device.gpu]
    .filter(Boolean).join("\n").toLowerCase();
}
