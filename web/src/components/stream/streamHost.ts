import { formatOsName } from "../../lib/deviceOs.ts";

// Device metadata may include an architecture or OS version after the name.
export function desktopHostOs(os = "") {
  const name = formatOsName(os.trim().split(/\s+/, 1)[0]);
  return name === "macOS" || name === "Windows" || name === "Linux" ? name : undefined;
}
