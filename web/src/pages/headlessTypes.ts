import type { Device } from "../lib/api";
import type { ClientMode } from "../lib/platform";
import type { HeadlessMode } from "../lib/toolWindow";

export interface HeadlessPageProps {
  mode: ClientMode;
  device: Pick<Device, "id" | "name" | "os"> & Partial<Pick<Device, "online" | "allow_remote_control">>;
  inline?: boolean;
  returnToStream?: boolean;
  initialTool: HeadlessMode;
  openDesktop?: () => void;
  onClose: () => void;
}
