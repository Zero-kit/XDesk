import { readBrowserStorage, writeBrowserStorage } from "./browserStorage.ts";
import { locale } from "../i18n/index.ts";
import { serverMessage } from "../i18n/errors.ts";
import { getServerBaseUrl, getServerTransportBaseUrl, getWsBaseUrl, invokeTauriStrict, isTauriRuntime } from "./platform.ts";
import type { AccountSnapshot, PreferenceFields } from "./accountSync.ts";

export interface User {
  id: string;
  username: string;
  is_admin: boolean;
  created_at: number;
}

export interface SessionInfo {
  id: string;
  user_id: string;
  device_name: string;
  user_agent: string;
  created_at: number;
  last_seen_at: number;
}

export interface Device {
  id: string;
  user_id: string;
  name: string;
  os: string;
  gpu: string;
  resolution: string;
  refresh_rate: number;
  codecs: string;
  allow_remote_control: boolean;
  mac_address: string;
  lan_ip?: string;
  version?: string;
  group_name?: string;
  notes?: string;
  last_seen_at: number;
  online: boolean;
  controller_online?: boolean;
  privacy_active?: boolean;
  files_available?: boolean;
  terminal_available?: boolean;
  cpu_percent?: number;
  mem_percent?: number;
}

export function isDeviceOnline(device: Pick<Device, "online" | "controller_online">): boolean {
  return device.online || device.controller_online === true;
}

export interface AuditLog {
  id: number;
  user_id: string;
  device_id: string;
  device_name: string;
  source_device?: string;
  action: string;
  remote_ip: string;
  detail: string;
  created_at: number;
}

export interface HealthInfo {
  revision?: string;
  build_sha256?: string;
  schema_version?: number;
  status: string;
  version: string;
  initialized?: boolean;
  registration_open: boolean;
  timestamp: number;
  rttMs?: number;
}

export interface AdminSettings {
  registration_open: boolean;
  total_users: number;
  online_hosts: number;
  online_controllers: number;
  public_host?: string;
  stun_url: string;
  turn_url: string;
  turn_user: string;
  turn_pass: string;
  turn_public_port?: string;
  embedded_turn_enabled: boolean;
  effective_stun_url?: string;
  effective_turn_url?: string;
  relay_ip?: string;
  turn_port?: string;
  turn_port_range?: string;
}

export interface RelayProbeResult {
  stun_url: string;
  turn_url: string;
  relay_ip: string;
  relay_ip_private: boolean;
  resolved_ip: string;
  stun_ok: boolean;
  stun_rtt_ms: number;
  stun_error?: string;
  turn_ok: boolean;
  turn_rtt_ms: number;
  turn_error?: string;
}

interface AuthResponse {
  token: string;
  session_id: string;
  user: User;
}

const TOKEN_KEY = "xdesk_auth_token";
const cookieMarker = "session:";
function sessionHeaders(token: string): Record<string, string> {
  return token.startsWith(cookieMarker)
    ? { "X-XDesk-Session": token.slice(cookieMarker.length) }
    : { Authorization: `Bearer ${token}` };
}

export function revokeBrowserSession() {
  const token = getStoredToken();
  if (token.startsWith(cookieMarker)) void deleteSession(token.slice(cookieMarker.length)).catch(() => {});
}

export function getStoredToken(): string {
  return readBrowserStorage(TOKEN_KEY) ?? "";
}

export function setStoredToken(token: string): void {
  writeBrowserStorage(TOKEN_KEY, token || null);
}

export function getOrCreateLocalDeviceId(accountScope: string): string {
  if (!accountScope) return "";
  const key = "xdesk.web-device." + accountScope;
  let id = readBrowserStorage(key);
  if (!id) {
    id = "dev_" + Math.random().toString(36).slice(2, 10) + Date.now().toString(36);
    writeBrowserStorage(key, id);
  }
  return id;
}

export class ApiError extends Error {
  readonly code: string;
  readonly status: number;
  constructor(code: string, status: number) {
    super(serverMessage(code));
    this.code = code;
    this.status = status;
    this.name = "ApiError";
  }
}

function handleUnauthorized(token: string, server: string) {
  if (!token || token !== getStoredToken() || server !== getServerBaseUrl()) return;
  setStoredToken("");
  window.dispatchEvent(new CustomEvent("xdesk:unauthorized"));
}

type RequestSession = { server: string; token: string; direct?: boolean };

async function request<T>(path: string, init: RequestInit = {}, session?: RequestSession): Promise<T> {
  const server = session?.server ?? getServerBaseUrl();
  const publicRequest = path === "/api/health" || path === "/api/auth/login" || path === "/api/auth/register";
  const token = publicRequest ? "" : session?.token ?? getStoredToken();
  const headers: Record<string, string> = {
    ...(init.body != null ? { "Content-Type": "application/json" } : {}),
    "Accept-Language": locale(),
    ...(init.headers as Record<string, string> | undefined),
  };
  if (token) Object.assign(headers, sessionHeaders(token));
  const browserLogin = (path === "/api/auth/login" || path === "/api/auth/register") &&
    !isTauriRuntime() && window.location.protocol === "https:" && server === window.location.origin;
  if (browserLogin) headers["X-XDesk-Session"] = "start";
  const transport = session?.direct ? server : getServerTransportBaseUrl(server);
  const resp = await fetch(transport + path, {
    ...init,
    redirect: "error",
    headers,
  });
  const data = await resp.json().catch(() => ({}));
  if (init.signal?.aborted) throw init.signal.reason;
  if (!resp.ok) {
    if (resp.status === 401) handleUnauthorized(token, server);
    throw new ApiError(data.error || `HTTP ${resp.status}`, resp.status);
  }
  if (browserLogin && data.cookie === true && data.session_id) {
    data.token = cookieMarker + data.session_id;
  }
  return data as T;
}

// Also works on embedded WebViews without AbortSignal.timeout.
async function timedRequest<T>(path: string, init: RequestInit = {}, session?: RequestSession): Promise<T> {
  const controller = new AbortController();
  const abort = () => controller.abort(init.signal?.reason);
  if (init.signal?.aborted) abort();
  else init.signal?.addEventListener("abort", abort, { once: true });
  const timer = window.setTimeout(() => controller.abort(), 10_000);
  try {
    return await request<T>(path, { ...init, signal: controller.signal }, session);
  } finally {
    window.clearTimeout(timer);
    init.signal?.removeEventListener("abort", abort);
  }
}

export function accountSyncAPI(server: string, token: string) {
  const session = { server, token };
  return {
    fetch: (signal?: AbortSignal) => timedRequest<AccountSnapshot>("/api/account/sync", { signal }, session),
    patch: (fields: PreferenceFields, device?: string) => request<{ sync_rev: number }>(
      device ? "/api/account/device-preferences/" + encodeURIComponent(device) : "/api/account/preferences",
      { method: "PATCH", body: JSON.stringify(fields) }, session,
    ),
    forward: (method: "POST" | "PATCH" | "DELETE", fields: PreferenceFields, id?: string) =>
      request<{ id: string; sync_rev: number }>(
        "/api/account/port-forward-rules" + (id ? "/" + encodeURIComponent(id) : ""),
        { method, body: method === "DELETE" ? undefined : JSON.stringify(fields) }, session,
      ),
  };
}

export async function fetchHealth(
  signal: AbortSignal, server = getServerBaseUrl(), { direct = false }: { direct?: boolean } = {},
): Promise<HealthInfo> {
  const t0 = performance.now();
  const res = await request<HealthInfo>("/api/health", {
    signal, credentials: "omit", cache: "no-store",
  }, { server, token: "", direct });
  if (res?.status !== "ok" || typeof res.version !== "string" || !res.version.trim() ||
      (res.initialized !== undefined && typeof res.initialized !== "boolean") || typeof res.registration_open !== "boolean") {
    throw new ApiError("invalid_health_response", 200);
  }
  return { ...res, rttMs: Math.round(performance.now() - t0) };
}

export function fetchICE(): Promise<{ ice_servers: RTCIceServer[] }> {
  return timedRequest("/api/ice");
}

export function factorRequest(body?: { action: string; password: string; code: string; ticket: string }) {
  return timedRequest<{ enabled?: boolean; secret?: string; ticket?: string; codes?: string[] }>("/api/auth/totp",
    body ? { method: "POST", body: JSON.stringify(body) } : {});
}

export function login(
  username: string,
  password: string,
  deviceName: string,
  clientInfo?: string,
  code?: string,
): Promise<AuthResponse> {
  return timedRequest<AuthResponse>("/api/auth/login", {
    method: "POST",
    body: JSON.stringify({ username, password, code, device_name: deviceName, client_info: clientInfo }),
  });
}

export function register(
  username: string,
  password: string,
  deviceName: string,
  clientInfo?: string,
  setupToken?: string,
): Promise<AuthResponse> {
  return timedRequest<AuthResponse>("/api/auth/register", {
    method: "POST",
    body: JSON.stringify({ username, password, device_name: deviceName, client_info: clientInfo, setup_token: setupToken }),
  });
}

export function fetchMe(signal?: AbortSignal): Promise<{ user: User; session_id: string }> {
  return request("/api/auth/me", { signal });
}

export function fetchWSTicket(signal?: AbortSignal): Promise<{ ticket: string }> {
  const path = "/api/auth/ws-ticket";
  return signal ? request(path, { method: "POST", signal }) : timedRequest(path, { method: "POST" });
}

export async function fetchDevicePreview(id: string, refresh = false, signal?: AbortSignal): Promise<string | null> {
  const token = getStoredToken();
  if (!token) return null;
  const server = getServerBaseUrl();
  const q = refresh ? "?refresh=1" : "";
  try {
    const resp = await fetch(
      `${getServerTransportBaseUrl(server)}/api/devices/${encodeURIComponent(id)}/preview${q}`,
      { signal, headers: sessionHeaders(token), redirect: "error" },
    );
    if (signal?.aborted) return null;
    if (resp.status === 401) handleUnauthorized(token, server);
    if (resp.status !== 200) return null;
    const blob = await resp.blob();
    if (signal?.aborted || token !== getStoredToken() || server !== getServerBaseUrl() || !blob?.size) return null;
    return URL.createObjectURL(blob);
  } catch {
    return null;
  }
}

export function changePassword(currentPassword: string, newPassword: string, signal?: AbortSignal): Promise<{ ok: boolean }> {
  return request("/api/auth/password", {
    method: "POST",
    signal,
    body: JSON.stringify({ current_password: currentPassword, new_password: newPassword }),
  });
}

export function fetchSessions(signal?: AbortSignal): Promise<{ sessions: SessionInfo[]; current_session_id: string }> {
  return request("/api/auth/sessions", { signal });
}

export function deleteSession(id: string, signal?: AbortSignal): Promise<{ ok: boolean }> {
  return request(`/api/auth/sessions/${encodeURIComponent(id)}`, { method: "DELETE", signal });
}

export function fetchDevices(): Promise<{ devices: Device[] }> {
  return timedRequest("/api/devices");
}

export function registerDevice(payload: Partial<Device> & { id: string; name: string }): Promise<{ device: Device }> {
  return timedRequest("/api/devices/register", {
    method: "POST",
    body: JSON.stringify(payload),
  });
}

export function assistanceInvite(id: string, revoke: boolean): Promise<{ code: string }> {
  return timedRequest(`/api/devices/${encodeURIComponent(id)}/assistance`, { method: revoke ? "DELETE" : "POST" });
}

export function fetchHostCredential(id: string): Promise<{ token: string }> {
  return timedRequest(`/api/devices/${encodeURIComponent(id)}/host-credential`, { method: "POST" });
}

export function updateDevice(
  id: string,
  patch: Partial<Pick<Device, "name" | "allow_remote_control" | "resolution" | "refresh_rate" | "gpu" | "codecs" | "group_name" | "notes">>,
): Promise<{ device: Device }> {
  return timedRequest(`/api/devices/${encodeURIComponent(id)}`, {
    method: "PATCH",
    body: JSON.stringify(patch),
  });
}

export function deleteDevice(id: string): Promise<{ ok: boolean }> {
  return request(`/api/devices/${encodeURIComponent(id)}`, { method: "DELETE" });
}

export function wakeDevice(id: string): Promise<{ ok: boolean; relayed_hosts: number }> {
  return timedRequest(`/api/devices/${encodeURIComponent(id)}/wake`, { method: "POST" });
}

export function sendDeviceCommand(
  id: string,
  action: "reboot" | "shutdown",
): Promise<{ ok: boolean }> {
  return request(`/api/devices/${encodeURIComponent(id)}/command`, {
    method: "POST",
    body: JSON.stringify({ action }),
  });
}

export function listAuditLogs(last?: AuditLog, signal?: AbortSignal): Promise<{ logs: AuditLog[]; more?: boolean }> {
  return request("/api/audit-logs" + (last ? `?before=${last.created_at}&id=${last.id}` : ""), { signal });
}

// Browser manifests come from the embedded server even when a client-mode
// override is set. Use the same HTTPS cookie / bearer handling as other APIs.
export function fetchUpdateCatalog(channel: "stable" | "preview") {
  return timedRequest<unknown>(`/api/releases/${channel}`, { cache: "no-store" },
    { server: window.location.origin, token: getStoredToken(), direct: true });
}

export interface UpgradeHost {
  id: string;
  name: string;
  owner: string;
  os: string;
  version: string;
  online: boolean;
  has_grant: boolean;
  status: "legacy" | "unknown_version" | "approval_required" | "offline" | "outside_window" | "account_access_seen";
  action: "local_required" | "review" | "candidate" | "current";
}

export interface UpgradeReport {
  target: string;
  minimum_host: string;
  maximum_target: string;
  target_in_window: boolean;
  hosts: UpgradeHost[];
  disabled: number;
  at_risk: number;
}

export function checkUpgradeHosts(tag: string): Promise<UpgradeReport> {
  return timedRequest("/api/admin/upgrade-check?target=" + encodeURIComponent(tag), { cache: "no-store" });
}

export function fetchAdminSettings(signal?: AbortSignal): Promise<AdminSettings> {
  return timedRequest("/api/admin/settings", { signal });
}

export function patchAdminSettings(patch: {
  registration_open?: boolean;
  public_host?: string;
  stun_url?: string;
  turn_url?: string;
  turn_user?: string;
  turn_pass?: string;
  turn_public_port?: string;
}): Promise<AdminSettings> {
  return timedRequest("/api/admin/settings", {
    method: "PATCH",
    body: JSON.stringify(patch),
  });
}

export function testAdminRelay(): Promise<RelayProbeResult> {
  return timedRequest("/api/admin/test-relay", { method: "POST" });
}

export function fetchAdminUsers(signal?: AbortSignal): Promise<{ users: User[] }> {
  return timedRequest("/api/admin/users", { signal });
}

export function adminCreateUser(username: string, password: string, signal?: AbortSignal): Promise<{ user: User }> {
  return request("/api/admin/users", {
    method: "POST",
    signal,
    body: JSON.stringify({ username, password }),
  });
}

export function adminResetUserPassword(id: string, newPassword: string, signal?: AbortSignal): Promise<{ ok: boolean }> {
  return request(`/api/admin/users/${encodeURIComponent(id)}/password`, {
    method: "POST",
    signal,
    body: JSON.stringify({ new_password: newPassword }),
  });
}

export function adminDeleteUser(id: string, signal?: AbortSignal): Promise<{ ok: boolean }> {
  return request(`/api/admin/users/${encodeURIComponent(id)}`, { method: "DELETE", signal });
}

export interface SignalingEnvelope {
  type: string;
  sync_rev?: number;
  scope?: string;
  candidate?: boolean;
  candidate_for?: string;
  successor_session_id?: string;
  from?: string;
  to?: string;
  session_id?: string;
  device_id?: string;
  online?: boolean;
  allow_remote_control?: boolean;
  privacy_active?: boolean;
  resolution?: string;
  refresh_rate?: number;
  codecs?: string;
  version?: string;
  cpu_percent?: number;
  mem_percent?: number;
  payload?: unknown;
  error?: string;
}

export class SignalingSocket {
  private ws: WebSocket | null = null;
  private ready = false;
  private listeners = new Set<(msg: SignalingEnvelope) => void>();
  private attempt: AbortController | null = null;
  private timer: number | null = null;
  private reconnectAttempt = 0;

  private readonly role: "controller" | "host";
  private readonly deviceId: string;
  constructor(role: "controller" | "host", deviceId = "") {
    this.role = role;
    this.deviceId = deviceId;
  }

  connect(): void {
    if (this.attempt || !getStoredToken()) return;
    this.clearTimer();
    const attempt = new AbortController();
    this.attempt = attempt;
    // Bound the entire handshake, including the HTTP response body, the
    // WebSocket upgrade and ws.ready. A bare socket open is not readiness.
    this.timer = window.setTimeout(() => {
      if (!this.ready) this.retry(attempt);
    }, 10_000);
    void this.open(attempt);
  }

  private async open(attempt: AbortController): Promise<void> {
    let ws: WebSocket;
    try {
      const res = await fetchWSTicket(attempt.signal);
      if (this.attempt !== attempt) return;
      if (!res.ticket) {
        this.retry(attempt);
        return;
      }
      const qs = new URLSearchParams({ role: this.role, ticket: res.ticket });
      if (this.deviceId) qs.set("device_id", this.deviceId);
      ws = new WebSocket(`${getWsBaseUrl()}/ws?${qs}`);
    } catch {
      this.retry(attempt);
      return;
    }
    this.ws = ws;
    ws.onmessage = (ev) => {
      if (this.attempt !== attempt) return;
      let msg: SignalingEnvelope | undefined;
      try {
        msg = JSON.parse(ev.data as string) as SignalingEnvelope;
      } catch {
        if (this.ready) return;
      }
      if (!this.ready) {
        if (msg?.type !== "ws.ready" || typeof msg.to !== "string" || !msg.to.trim()) {
          this.protocolError();
          return;
        }
        this.clearTimer();
        this.ready = true;
        this.reconnectAttempt = 0;
      } else if (msg?.type === "ws.ready") {
        return;
      } else if (msg?.type === "protocol.error") {
        this.protocolError();
        return;
      }
      if (msg) this.listeners.forEach(fn => fn(msg));
    };
    ws.onerror = ws.onclose = () => this.retry(attempt);
  }

  private protocolError(): void {
    this.close();
    this.listeners.forEach(fn => fn({ type: "protocol.error" }));
  }

  private retry(attempt: AbortController): void {
    if (this.attempt !== attempt) return;
    this.stopAttempt();
    const delay = Math.min(30_000, 2500 * 2 ** this.reconnectAttempt);
    this.reconnectAttempt = Math.min(this.reconnectAttempt + 1, 4);
    const timer = window.setTimeout(() => {
      if (this.timer !== timer) return;
      this.timer = null;
      this.connect();
    }, delay);
    this.timer = timer;
  }

  private clearTimer(): void {
    if (this.timer !== null) window.clearTimeout(this.timer);
    this.timer = null;
  }

  private stopAttempt(): void {
    this.clearTimer();
    // Invalidate callbacks before abort/close can dispatch further events.
    const attempt = this.attempt;
    const ws = this.ws;
    this.attempt = null;
    this.ws = null;
    this.ready = false;
    attempt?.abort();
    ws?.close();
  }

  send(msg: SignalingEnvelope): boolean {
    if (!this.ready || !this.ws || this.ws.readyState !== WebSocket.OPEN) return false;
    try {
      this.ws.send(JSON.stringify(msg));
      return true;
    } catch {
      return false;
    }
  }

  onMessage(fn: (msg: SignalingEnvelope) => void): () => void {
    this.listeners.add(fn);
    return () => this.listeners.delete(fn);
  }

  close(): void {
    this.stopAttempt();
    this.reconnectAttempt = 0;
  }
}

export type PolicyChannel = "stable" | "preview";

export interface DeviceUpdatePolicy {
  update_policy_epoch: string;
  device_id: string;
  update_channel: "" | PolicyChannel;
  update_channel_locked: boolean;
  update_channel_rev: number;
  effective_update_channel: PolicyChannel;
  reported_update_channel: "" | PolicyChannel;
  reported_update_channel_rev: number | null;
  reported_update_version: string;
  reported_build_code: number;
  reported_update_installer?: string;
  latest_update_task_status?: DeviceUpdateTask["status"] | "";
  latest_update_task_version?: string;
}

export interface UpdatePolicies {
  account_update_channel: PolicyChannel;
  local_device_id: string;
  devices: DeviceUpdatePolicy[];
}

export function fetchUpdatePolicies(): Promise<UpdatePolicies> {
  return request("/api/account/update-channel");
}

export function saveDefaultUpdateChannel(channel: PolicyChannel): Promise<UpdatePolicies> {
  return request("/api/account/update-channel", {
    method: "PATCH",
    body: JSON.stringify({ update_channel: channel }),
  });
}

export function saveDeviceUpdatePolicy(id: string, channel: DeviceUpdatePolicy["update_channel"], locked: boolean): Promise<UpdatePolicies> {
  return request(`/api/devices/${encodeURIComponent(id)}/update-channel`, {
    method: "PATCH",
    body: JSON.stringify({ update_channel: channel, update_channel_locked: locked }),
  });
}

export interface LocalDeviceIdentity {
  id: string;
  credential: string;
}

export async function loadDesktopDeviceIdentity(accountScope: string, replaceConflicting = false): Promise<LocalDeviceIdentity> {
  return invokeTauriStrict<LocalDeviceIdentity>("local_device_identity", { accountScope, replaceConflicting });
}

export function bindUpdateDevice(identity: LocalDeviceIdentity): Promise<UpdatePolicies> {
  return request("/api/update-device/bind", {
    method: "POST",
    body: JSON.stringify({ device_id: identity.id, device_credential: identity.credential }),
  });
}

export function reportUpdatePolicy(channel: PolicyChannel, revision: number, version: string, installer = ""): Promise<void> {
  return request("/api/update-device/receipt", {
    method: "POST",
    body: JSON.stringify({ channel, revision, version, installer }),
  });
}

const deviceUpdateTaskStatuses = [
  "pending", "downloading", "verifying", "awaiting_confirmation", "installing",
  "succeeded", "satisfied", "failed", "timed_out", "canceled",
] as const;

export interface DeviceUpdateTask {
  id: string;
  device_id: string;
  policy_rev: number;
  channel: PolicyChannel;
  target_version: string;
  target_build_code: number;
  asset_url: string;
  asset_sha256: string;
  status: (typeof deviceUpdateTaskStatuses)[number];
  error_message: string;
}

export async function fetchDeviceUpdateTask(deviceId?: string): Promise<DeviceUpdateTask | null> {
  const task = await timedRequest<DeviceUpdateTask | null>(
    deviceId ? `/api/devices/${encodeURIComponent(deviceId)}/update-task` : "/api/update-device/task",
  );
  return task && typeof task.id === "string" && deviceUpdateTaskStatuses.includes(task.status) ? task : null;
}

export async function createDeviceUpdateTask(deviceId: string): Promise<DeviceUpdateTask> {
  const task = await timedRequest<DeviceUpdateTask>(
    "/api/devices/" + encodeURIComponent(deviceId) + "/update-task", { method: "POST" },
  );
  if (!task?.id || task.device_id !== deviceId || task.status !== "pending" || !task.target_version) {
    throw new ApiError("invalid_update_task", 502);
  }
  return task;
}

export function cancelDeviceUpdateTask(deviceId: string, id: string, endWaiting = false): Promise<void> {
  const query = endWaiting ? "?end_waiting=1" : "";
  return request(`/api/devices/${encodeURIComponent(deviceId)}/update-task/${encodeURIComponent(id)}${query}`, { method: "DELETE" });
}

export function reportDeviceUpdateTask(id: string, status: DeviceUpdateTask["status"], version = "", error = ""): Promise<void> {
  return timedRequest(`/api/update-device/task/${encodeURIComponent(id)}`, {
    method: "POST", body: JSON.stringify({ status, version, error }),
  });
}

export function requestAccountPairing(deviceId: string, publicKey: string) {
  return timedRequest<{sealed: string}>(`/api/devices/${encodeURIComponent(deviceId)}/account-pairing`, {
    method: "POST",
    body: JSON.stringify({ public_key: publicKey }),
    cache: "no-store",
  });
}
