import { tr } from "../i18n/index.ts";
import { invokeTauri, type ClientMode } from "./platform.ts";

const tools = ["workspace", "files", "terminal", "port_forward"] as const;
export type HeadlessMode = typeof tools[number];
export type QuickTool = Exclude<HeadlessMode, "workspace" | "port_forward">;

export function toolWindowTarget(): { deviceId: string; tool: HeadlessMode } | null {
  if (typeof window === "undefined") return null;
  const query = new URLSearchParams(window.location.search);
  for (const tool of tools) {
    if (tool === "port_forward") continue;
    const deviceId = query.get(tool);
    if (deviceId) return { deviceId, tool };
  }
  const desktop = window as Window & {
    __XDESK_TOOL_DEVICE_ID__?: string;
    __XDESK_TOOL_MODE__?: string;
  };
  const deviceId = desktop.__XDESK_TOOL_DEVICE_ID__?.trim();
  const tool = tools.find(value => value === desktop.__XDESK_TOOL_MODE__);
  return deviceId && tool ? { deviceId, tool } : null;
}

export async function openToolWindow(
  mode: ClientMode,
  device: { id: string; name: string },
  tool: HeadlessMode,
  options: { newWindow?: boolean; notify?: (message: string) => void } = {},
): Promise<boolean> {
  const opened = await tryOpenTool(mode, device, tool, options.newWindow);
  if (!opened) options.notify?.(tr(mode === "desktop" ? "toolWindowFailed" : "allowPopups"));
  return opened;
}

async function tryOpenTool(
  mode: ClientMode,
  device: { id: string; name: string },
  tool: HeadlessMode,
  newWindow = false,
): Promise<boolean> {
  if (mode === "desktop") {
    return (
      (await invokeTauri<boolean>("open_tool_window", {
        deviceId: device.id,
        deviceName: device.name,
        toolMode: tool,
        newWindow,
      })) === true
    );
  }

  if (tool === "port_forward") return false;

  // Passing the URL again reloads an existing tab and cancels its transfers.
  const id = encodeURIComponent(device.id);
  const url = new URL(`/?${tool}=${id}`, window.location.origin);
  if (tool === "terminal" && newWindow) return !!window.open(url.href, "_blank");
  const target = window.open("", `xdesk-${tool}-${id}`);
  if (!target) return false;
  try {
    if (target.location.href === "about:blank") target.location.replace(url.href);
    else if (target.location.href === url.href) target.dispatchEvent(new Event("xdesk:activate-tool"));
    else return !!window.open(url.href, "_blank");
    target.focus();
    return true;
  } catch {
    // A user may have navigated the named tab to another site.
    return !!window.open(url.href, "_blank");
  }
}
