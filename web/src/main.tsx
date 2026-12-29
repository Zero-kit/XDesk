import { lazy, StrictMode, Suspense, useSyncExternalStore } from "react";
import { createRoot } from "react-dom/client";
import { App } from "./App";
import { GlobalTooltip } from "./components/GlobalTooltip";
import { isTauriRuntime } from "./lib/platform";
import "./index.css";

const ServerApproval = lazy(() => import("./components/auth/ServerApproval").then(m => ({ default: m.ServerApproval })));
const HostSessionsBadge = lazy(() => import("./components/HostSessionsBadge").then(m => ({ default: m.HostSessionsBadge })));
const InstallPage = lazy(() => import("./pages/InstallPage"));
const onHash = (notify: () => void) => {
  window.addEventListener("hashchange", notify);
  return () => window.removeEventListener("hashchange", notify);
};
function Client() {
  const install = useSyncExternalStore(onHash, () => !isTauriRuntime() && location.hash === "#install");
  return install ? <Suspense fallback={null}><InstallPage /></Suspense> : <App />;
}
const approval = isTauriRuntime() && window.__XDESK_SERVER_APPROVAL__;
const hostSessions = new URLSearchParams(location.search).has("host-sessions");
document.documentElement.toggleAttribute("data-host-sessions", hostSessions);
createRoot(document.getElementById("root")!).render(
  <StrictMode>
    <Suspense fallback={null}>
      {approval ? <ServerApproval proposal={approval} /> : hostSessions ? <HostSessionsBadge /> : <Client />}
    </Suspense>
    <GlobalTooltip />
  </StrictMode>,
);
