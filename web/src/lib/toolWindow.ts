import type { HeadlessMode } from "../hooks/useHeadlessSession";
import { invokeTauri, type ClientMode } from "./platform.ts";

export async function openToolWindow(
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
