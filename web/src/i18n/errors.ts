import hostMessages from "../../../server/internal/messages/catalog.json" with { type: "json" };
import { locale, type Locale, type MessageKey, tr } from "./index.ts";

const messages: Record<string, MessageKey> = {
  forbidden: "denied",
  invalid_pairing_request: "accountAccessFailed",
  account_pairing_busy: "rateLimited",
  account_pairing_timeout: "accountAccessFailed",
  account_pairing_failed: "accountAccessFailed",
  assistance_unavailable: "assistFailed",
  admin_required: "adminRequired",
  cannot_delete_self: "cannotDeleteSelf",
  db_error: "databaseError",
  device_mac_unavailable: "noMacAddressReported",
  invalid_update_policy: "invalidUpdatePolicy",
  update_device_not_bound: "updateDeviceNotBound",
  update_task_channel_mismatch: "updateTaskChannelMismatch",
  update_task_server_connection_failed: "updateTaskServerConnectionFailed",
  update_policy_changed: "updatePolicyChanged",
  installer_check_failed: "installCheckFailed",
  update_catalog_unavailable: "updateCatalogUnavailable",
  invalid_update_task: "commandFailed",
  update_asset_unavailable: "noUpdatePackageAvailable",
  device_not_found: "deviceNotFound",
  device_offline: "deviceIsOffline",
  device_power_failed: "remotePowerRejected",
  device_power_timeout: "remotePowerTimeout",
  device_owned_by_another_account: "deviceAlreadyOwned",
  hash_error: "hashError",
  host_remote_control_disabled: "targetAccessDenied",
  invalid_credentials: "incorrectUsernameOrPassword",
  factor_error: "requestFailed",
  factor_required: "factorCode",
  invalid_factor: "factorInvalid",
  factor_state_changed: "factorChanged",
  invalid_current_password: "wrongCurrentPassword",
  invalid_cursor: "invalidCursor",
  invalid_jpeg: "invalidImage",
  invalid_json: "invalidRequest",
  invalid_request: "invalidRequest",
  invalid_preference: "invalidRequest",
  account_template_not_found: "accountTemplateNotFound",
  account_template_changed: "accountTemplateChanged",
  account_template_limit: "accountTemplateLimit",
  invalid_stun_url: "invalidStunUrl",
  invalid_turn_url: "invalidTurnUrl",
  invalid_turn_public_port: "invalidTurnPort",
  invalid_username_or_password_min_6: "invalidCredentialsLength",
  device_wake_failed: "wakeFailed",
  device_wake_timeout: "wakeTimeout",
  no_online_relay_host: "wakeRelayRequired",
  username_too_short: "invalidCredentialsLength",
  password_min_15: "passwordTooShort",
  password_min_6: "passwordTooShort",
  password_max_72_bytes: "passwordTooLong",
  registration_closed: "registrationClosed",
  session_not_found: "sessionNotFound",
  target_offline: "targetDeviceIsOffline",
  token_error: "tokenError",
  too_many_requests: "rateLimited",
  unauthorized: "signInRequired",
  unsupported_action: "unsupportedAction",
  user_not_found: "userNotFound",
  username_already_exists: "usernameAlreadyTaken",
};

export function serverMessage(code: string): string {
  return Object.hasOwn(messages, code) ? tr(messages[code]) : code;
}

// Matches the Go viewer and the mobile core. Legacy and unknown host versions
// keep their original diagnostic instead of displaying a missing key.
export interface ControlMessages {
  message_code?: unknown;
  message_args?: unknown;
  message?: unknown;
  error_code?: unknown;
  error_args?: unknown;
  error?: unknown;
}

export function localizeControl(packet: ControlMessages, language: Locale = locale()) {
  for (const field of ["message", "error"] as const) {
    const code = packet[`${field}_code`];
    if (typeof code !== "string" || !code) continue;
    if (!Object.hasOwn(hostMessages, code)) {
      packet[field] ??= code;
      continue;
    }
    const args = packet[`${field}_args`];
    const text = hostMessages[code as keyof typeof hostMessages][language === "en-US" ? 1 : 0];
    if (text.includes("{0}") && (!Array.isArray(args) || args.length < (text.includes("{1}") ? 2 : 1))) {
      packet[field] ??= code;
      continue;
    }
    packet[field] = text.replace(/\{(\d+)\}/g, (_, i) => String((args as string[])[i]));
  }
}

export function controlError(packet: ControlMessages) {
  const copy = { ...packet };
  localizeControl(copy);
  return typeof copy.error === "string" ? copy.error : "";
}
