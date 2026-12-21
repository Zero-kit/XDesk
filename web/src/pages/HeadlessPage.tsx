import type { HeadlessPageProps } from "./headlessTypes";
import { FileManagerPage } from "./FileManagerPage";
import { TerminalPage } from "./TerminalPage";
import { WorkspacePage } from "./WorkspacePage";

export function HeadlessPage(props: HeadlessPageProps) {
  switch (props.initialTool) {
    case "workspace":
      return <WorkspacePage {...props} />;
    case "terminal":
      return <TerminalPage {...props} />;
    case "files":
      return <FileManagerPage {...props} />;
  }
}
