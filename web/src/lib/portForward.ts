import { tr, type MessageKey } from "../i18n/index.ts";
import { invokeTauriStrict } from "./platform.ts";
import { accountSyncOwner, accountSyncRevision, forwardTemplates, subscribeAccountSync, type ForwardProtocol } from "./accountSync.ts";

export interface ForwardRule {
  protocol: ForwardProtocol;
  id: string;
  device_id: string;
  name: string;
  local_port: number;
  listen_all_ipv4?: boolean;
  target_host: string;
  target_port: number;
}

export interface ForwardStatus extends ForwardRule {
  listening: boolean;
  enabling?: boolean;
  active_connections: number;
  error?: string;
  template_local_port?: number;
  local_port_override?: number | null;
  applied_revision?: number;
}

export function forwardRequest<T>(command: Record<string, unknown>, expectedScope?: string) {
  const accountScope = accountSyncOwner();
  if (!accountScope || (expectedScope !== undefined && expectedScope !== accountScope)) {
    return Promise.reject(new Error("port_forward_helper_missing"));
  }
  return invokeTauriStrict<T>("port_forward_request", { command, accountScope });
}

export async function applyForwardTemplates(owner = accountSyncOwner()) {
  const revision = accountSyncRevision();
  const rows = forwardTemplates();
  if (!rows || revision < 0) throw new Error("forward_snapshot_unavailable");
  await forwardRequest({ action: "reconcile", revision, rules: rows }, owner);
  return revision;
}

export async function configureForwardRuntime(id: string, options: {
  listen_all_ipv4: boolean; local_port_override: number | null;
}, expectedTemplateRevision: number, owner = accountSyncOwner()) {
  const revision = await applyForwardTemplates(owner);
  if (forwardTemplates()?.find(row => row.id === id)?.rev !== expectedTemplateRevision) {
    throw new Error("port_forward_template_changed");
  }
  await forwardRequest({ action: "configure_runtime", id, revision, options }, owner);
  return revision;
}

export function watchForwardTemplates(owner: string, started: Promise<unknown>) {
  let disposed = false;
  let running = false;
  let dirty = false;
  let applied = -1;
  const announce = (error?: unknown) => {
    if (!disposed) window.dispatchEvent(new CustomEvent(forwardTemplatesEvent, { detail: error }));
  };
  const flush = async () => {
    if (running || disposed || accountSyncOwner() !== owner || !forwardTemplates()) return;
    running = true;
    try {
      await started;
      if (disposed || accountSyncOwner() !== owner) return;
      if (accountSyncRevision() > applied) applied = await applyForwardTemplates(owner);
      announce();
    } catch (error) {
      announce(error);
    } finally {
      running = false;
      if (dirty) {
        dirty = false;
        void flush();
      }
    }
  };
  const invalidate = () => {
    if (running) dirty = true;
    else void flush();
  };
  const unsubscribe = subscribeAccountSync(invalidate);
  invalidate();
  return () => { disposed = true; unsubscribe(); };
}

export const forwardTemplatesEvent = "xdesk:forward-templates";

const errors: Record<string, MessageKey> = {
  port_forward_port_occupied: "forwardPortOccupied",
  port_forward_port_in_use: "forwardPortInUse",
  port_forward_bind_failed: "forwardBindFailed",
  port_forward_device_offline: "forwardOffline",
  port_forward_disabled: "forwardDisabled",
  port_forward_session_revoked: "forwardRevoked",
  port_forward_session_expired: "forwardAuditLogout",
  port_forward_target_denied: "forwardDenied",
  port_forward_dns_failed: "forwardDNSFailed",
  port_forward_connect_failed: "forwardConnectionFailed",
  port_forward_connection_refused: "forwardConnectionRefused",
  port_forward_connection_timeout: "forwardConnectionTimeout",
  port_forward_connection_limit: "forwardLimit",
  port_forward_invalid_rule: "forwardInvalidRule",
  port_forward_stop_before_scope_change: "forwardStopBeforeScopeChange",
  port_forward_local_options_changed: "forwardLocalOptionsChanged",
  port_forward_template_changed: "forwardTemplateChanged",
  port_forward_protocol_error: "forwardProtocolFailed",
  port_forward_helper_missing: "forwardUnavailable",
  port_forward_enabling: "forwardEnabling",
  forward_snapshot_unavailable: "forwardSnapshotUnavailable",
};

export function forwardError(error: unknown, fallback: MessageKey = "forwardOperationFailed") {
  const code = error instanceof Error ? error.message : String(error);
  const label = errors[code];
  return label ? tr(label) : error instanceof Error && error.name === "ApiError" ? error.message : tr(fallback);
}

export function forwardBindHost(listenAllIPv4?: boolean) {
  return listenAllIPv4 ? "0.0.0.0" : "127.0.0.1";
}

export function localForwardAddress(port: number | string, listenAllIPv4?: boolean) {
  return `${forwardBindHost(listenAllIPv4)}:${port}`;
}

export function forwardTargetHost(host: string) {
  return host.trim() || "127.0.0.1";
}

export function forwardTarget(host: string, port: number | string) {
  return `${host.includes(":") ? `[${host}]` : host}:${port}`;
}
