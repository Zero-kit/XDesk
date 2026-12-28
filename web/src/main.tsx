import { lazy, StrictMode, Suspense } from "react";
import { createRoot } from "react-dom/client";
import { App } from "./App";
import { GlobalTooltip } from "./components/GlobalTooltip";
import "./index.css";

const HostSessionsBadge = lazy(() => import("./components/HostSessionsBadge").then(m => ({ default: m.HostSessionsBadge })));
const hostSessions = new URLSearchParams(location.search).has("host-sessions");
document.documentElement.toggleAttribute("data-host-sessions", hostSessions);
createRoot(document.getElementById("root")!).render(
  <StrictMode>
    {hostSessions ? <Suspense fallback={null}><HostSessionsBadge /></Suspense> : <App />}
    <GlobalTooltip />
  </StrictMode>,
);
