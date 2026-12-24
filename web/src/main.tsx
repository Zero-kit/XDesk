import { StrictMode } from "react";
import { createRoot } from "react-dom/client";
import { App } from "./App";
import { GlobalTooltip } from "./components/GlobalTooltip";
import { HostSessionsBadge } from "./components/HostSessionsBadge";
import "./index.css";

const hostSessions = new URLSearchParams(location.search).has("host-sessions");
document.documentElement.toggleAttribute("data-host-sessions", hostSessions);
createRoot(document.getElementById("root")!).render(
  <StrictMode>
    {hostSessions ? <HostSessionsBadge /> : <App />}
    <GlobalTooltip />
  </StrictMode>,
);
