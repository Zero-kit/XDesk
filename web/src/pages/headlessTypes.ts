import type { Device } from "../lib/api";
import type { ClientMode } from "../lib/platform";
import type { HeadlessMode } from "../lib/toolWindow";

export interface HeadlessPageProps {
  mode: ClientMode;
  device: Pick<Device, "id" | "name" | "os">;
  inline?: boolean;
  returnToStream?: boolean;
  initialTool: HeadlessMode;
  openDesktop?: () => void;
  onClose: () => void;
}
