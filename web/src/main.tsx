import { StrictMode } from "react";
import { createRoot } from "react-dom/client";
import { App } from "./App";
import { GlobalTooltip } from "./components/GlobalTooltip";
import { HostSessionsBadge } from "./components/HostSessionsBadge";
import "./index.css";

createRoot(document.getElementById("root")!).render(
  <StrictMode>
    {new URLSearchParams(location.search).has("host-sessions") ? <HostSessionsBadge /> : <App />}
    <GlobalTooltip />
  </StrictMode>,
);
