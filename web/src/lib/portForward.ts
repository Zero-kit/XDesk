import { tr, type MessageKey } from "../i18n/index.ts";
import { invokeTauriStrict } from "./platform.ts";

export interface ForwardRule {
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
}

export function forwardRequest<T>(command: Record<string, unknown>) {
  return invokeTauriStrict<T>("port_forward_request", { command });
}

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
  port_forward_protocol_error: "forwardProtocolFailed",
  port_forward_helper_missing: "forwardUnavailable",
  port_forward_enabling: "forwardEnabling",
};

export function forwardError(error: unknown, fallback: MessageKey = "forwardOperationFailed") {
  const code = error instanceof Error ? error.message : String(error);
  return tr(errors[code] ?? fallback);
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
