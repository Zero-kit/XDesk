import type { Device } from "../lib/api";
import type { ClientMode } from "../lib/platform";
import type { HeadlessMode } from "../hooks/useHeadlessSession";

export interface HeadlessPageProps {
  mode: ClientMode;
  device: Pick<Device, "id" | "name" | "os">;
  initialTool: HeadlessMode;
  openDesktop?: () => void;
  onClose: () => void;
}
