import type { HeadlessPageProps } from "./headlessTypes";
import { FileManagerPage } from "./FileManagerPage";
import { TerminalPage } from "./TerminalPage";
import { PortForwardPage } from "./PortForwardPage";
import { WorkspacePage } from "./WorkspacePage";

export function HeadlessPage(props: HeadlessPageProps) {
  switch (props.initialTool) {
    case "workspace":
      return <WorkspacePage {...props} />;
    case "terminal":
      return <TerminalPage {...props} />;
    case "port_forward":
      return props.mode === "desktop" ? <PortForwardPage {...props} /> : null;
    case "files":
      return <FileManagerPage {...props} />;
  }
}
