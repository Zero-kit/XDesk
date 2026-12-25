import { locale } from "../i18n/index.ts";
import { serverMessage } from "../i18n/errors.ts";
import { getServerBaseUrl, getWsBaseUrl, invokeTauriStrict } from "./platform";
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

export function getStoredToken(): string {
  return localStorage.getItem(TOKEN_KEY) || "";
}

export function setStoredToken(token: string): void {
  if (token) {
    localStorage.setItem(TOKEN_KEY, token);
  } else {
    localStorage.removeItem(TOKEN_KEY);
  }
}

export function getOrCreateLocalDeviceId(accountScope: string): string {
  if (!accountScope) return "";
  const key = "xdesk.web-device." + accountScope;
  let id = localStorage.getItem(key);
  if (!id) {
    id = "dev_" + Math.random().toString(36).slice(2, 10) + Date.now().toString(36);
    localStorage.setItem(key, id);
  }
  return id;
}

export class ApiError extends Error {
  constructor(
    public readonly code: string,
    public status: number,
  ) {
    super(serverMessage(code));
    this.name = "ApiError";
  }
}

async function request<T>(path: string, init: RequestInit = {}, session?: { server: string; token: string }): Promise<T> {
  const token = session ? session.token : getStoredToken();
  const headers: Record<string, string> = {
    "Content-Type": "application/json",
    "Accept-Language": locale(),
    ...(init.headers as Record<string, string> | undefined),
  };
  if (token) {
    headers.Authorization = `Bearer ${token}`;
  }
  const resp = await fetch((session?.server ?? getServerBaseUrl()) + path, {
    ...init,
    headers,
  });
  const data = await resp.json().catch(() => ({}));
  if (!resp.ok) {
    if (
      resp.status === 401 &&
      token &&
      token === getStoredToken() &&
      (!session || session.server === getServerBaseUrl()) &&
      path !== "/api/auth/login" &&
      path !== "/api/auth/register"
    ) {
      setStoredToken("");
      window.dispatchEvent(new CustomEvent("xdesk:unauthorized"));
    }
    throw new ApiError(data.error || `HTTP ${resp.status}`, resp.status);
  }
  return data as T;
}

export function accountSyncAPI(server: string, token: string) {
  const session = { server, token };
  return {
    fetch: () => request<AccountSnapshot>("/api/account/sync", {}, session),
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

export async function fetchHealth(): Promise<HealthInfo> {
  const t0 = performance.now();
  const res = await request<HealthInfo>("/api/health");
  res.rttMs = Math.round(performance.now() - t0);
  return res;
}

export function fetchICE(): Promise<{ ice_servers: RTCIceServer[] }> {
  return request("/api/ice");
}

export function login(
  username: string,
  password: string,
  deviceName: string,
  clientInfo?: string,
): Promise<AuthResponse> {
  return request<AuthResponse>("/api/auth/login", {
    method: "POST",
    body: JSON.stringify({ username, password, device_name: deviceName, client_info: clientInfo }),
  });
}

export function register(
  username: string,
  password: string,
  deviceName: string,
  clientInfo?: string,
): Promise<AuthResponse> {
  return request<AuthResponse>("/api/auth/register", {
    method: "POST",
    body: JSON.stringify({ username, password, device_name: deviceName, client_info: clientInfo }),
  });
}

export function fetchMe(): Promise<{ user: User; session_id: string }> {
  return request("/api/auth/me");
}

export function fetchWSTicket(): Promise<{ ticket: string }> {
  return request("/api/auth/ws-ticket", { method: "POST" });
}

export async function fetchDevicePreview(id: string, refresh = false): Promise<string | null> {
  const token = getStoredToken();
  if (!token) return null;
  const q = refresh ? "?refresh=1" : "";
  try {
    const resp = await fetch(
      `${getServerBaseUrl()}/api/devices/${encodeURIComponent(id)}/preview${q}`,
      { headers: { Authorization: `Bearer ${token}` } },
    );
    if (resp.status !== 200) return null;
    const blob = await resp.blob();
    if (!blob || blob.size === 0) return null;
    return URL.createObjectURL(blob);
  } catch {
    return null;
  }
}

export function changePassword(currentPassword: string, newPassword: string): Promise<{ ok: boolean }> {
  return request("/api/auth/password", {
    method: "POST",
    body: JSON.stringify({ current_password: currentPassword, new_password: newPassword }),
  });
}

export function fetchSessions(): Promise<{ sessions: SessionInfo[]; current_session_id: string }> {
  return request("/api/auth/sessions");
}

export function deleteSession(id: string): Promise<{ ok: boolean }> {
  return request(`/api/auth/sessions/${encodeURIComponent(id)}`, { method: "DELETE" });
}

export function fetchDevices(): Promise<{ devices: Device[] }> {
  return request("/api/devices");
}

export function registerDevice(payload: Partial<Device> & { id: string; name: string }): Promise<{ device: Device }> {
  return request("/api/devices/register", {
    method: "POST",
    body: JSON.stringify(payload),
  });
}

export function updateDevice(
  id: string,
  patch: Partial<Pick<Device, "name" | "allow_remote_control" | "resolution" | "refresh_rate" | "gpu" | "codecs" | "group_name" | "notes">>,
): Promise<{ device: Device }> {
  return request(`/api/devices/${encodeURIComponent(id)}`, {
    method: "PATCH",
    body: JSON.stringify(patch),
  });
}

export function deleteDevice(id: string): Promise<{ ok: boolean }> {
  return request(`/api/devices/${encodeURIComponent(id)}`, { method: "DELETE" });
}

export function wakeDevice(id: string): Promise<{ ok: boolean; relayed_hosts: number }> {
  return request(`/api/devices/${encodeURIComponent(id)}/wake`, { method: "POST" });
}

export function sendDeviceCommand(
  id: string,
  action: "update" | "reboot" | "shutdown",
): Promise<{ ok: boolean }> {
  return request(`/api/devices/${encodeURIComponent(id)}/command`, {
    method: "POST",
    body: JSON.stringify({ action }),
  });
}

export function listAuditLogs(last?: AuditLog): Promise<{ logs: AuditLog[]; more?: boolean }> {
  return request("/api/audit-logs"+(last ? `?before=${last.created_at}&id=${last.id}` : ""));
}

export function fetchAdminSettings(): Promise<AdminSettings> {
  return request("/api/admin/settings");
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
  return request("/api/admin/settings", {
    method: "PATCH",
    body: JSON.stringify(patch),
  });
}

export function testAdminRelay(): Promise<RelayProbeResult> {
  return request("/api/admin/test-relay", { method: "POST" });
}

export function fetchAdminUsers(): Promise<{ users: User[] }> {
  return request("/api/admin/users");
}

export function adminCreateUser(username: string, password: string): Promise<{ user: User }> {
  return request("/api/admin/users", {
    method: "POST",
    body: JSON.stringify({ username, password }),
  });
}

export function adminResetUserPassword(id: string, newPassword: string): Promise<{ ok: boolean }> {
  return request(`/api/admin/users/${encodeURIComponent(id)}/password`, {
    method: "POST",
    body: JSON.stringify({ new_password: newPassword }),
  });
}

export function adminDeleteUser(id: string): Promise<{ ok: boolean }> {
  return request(`/api/admin/users/${encodeURIComponent(id)}`, { method: "DELETE" });
}

export const PROTOCOL_VERSION = 1;

export interface SignalingEnvelope {
  type: string;
  sync_rev?: number;
  scope?: string;
  protocol_version?: number;
  candidate?: boolean;
  candidate_for?: string;
  from?: string;
  to?: string;
  session_id?: string;
  device_id?: string;
  online?: boolean;
  allow_remote_control?: boolean;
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
  private listeners = new Set<(msg: SignalingEnvelope) => void>();
  private closedByUser = false;
  private reconnectTimer: number | null = null;
  private reconnectAttempt = 0;
  private connectSeq = 0;

  constructor(
    private role: "controller" | "host",
    private deviceId = "",
  ) {}

  connect(): void {
    if (!getStoredToken()) return;
    this.closedByUser = false;
    const seq = ++this.connectSeq;
    void (async () => {
      const qs = new URLSearchParams({ role: this.role });
      if (this.deviceId) qs.set("device_id", this.deviceId);
      try {
        const res = await fetchWSTicket();
        if (!res.ticket) {
          this.scheduleReconnect();
          return;
        }
        qs.set("ticket", res.ticket);
      } catch {
        this.scheduleReconnect();
        return;
      }
      if (this.closedByUser || seq !== this.connectSeq) return;
      this.openSocket(`${getWsBaseUrl()}/ws?${qs.toString()}`);
    })();
  }

  private scheduleReconnect(): void {
    if (this.closedByUser) return;
    const delay = Math.min(30000, 2500 * Math.pow(2, this.reconnectAttempt));
    this.reconnectAttempt = Math.min(this.reconnectAttempt + 1, 4);
    this.reconnectTimer = window.setTimeout(() => this.connect(), delay);
  }

  private openSocket(url: string): void {
    const ws = new WebSocket(url);
    this.ws = ws;

    ws.onopen = () => {
      this.reconnectAttempt = 0;
    };

    ws.onmessage = (ev) => {
      if (this.ws !== ws) return;
      try {
        const msg = JSON.parse(ev.data as string) as SignalingEnvelope;
        this.listeners.forEach((fn) => fn(msg));
      } catch {
        // ignore malformed packets
      }
    };

    ws.onclose = () => {
      if (this.ws !== ws) return;
      this.ws = null;
      if (!this.closedByUser) {
        const delay = Math.min(30000, 2500 * Math.pow(2, this.reconnectAttempt));
        this.reconnectAttempt = Math.min(this.reconnectAttempt + 1, 4);
        this.reconnectTimer = window.setTimeout(() => this.connect(), delay);
      }
    };
  }

  send(msg: SignalingEnvelope): void {
    if (this.ws && this.ws.readyState === WebSocket.OPEN) {
      this.ws.send(JSON.stringify(msg));
    }
  }

  onMessage(fn: (msg: SignalingEnvelope) => void): () => void {
    this.listeners.add(fn);
    return () => this.listeners.delete(fn);
  }

  close(): void {
    this.closedByUser = true;
    if (this.reconnectTimer !== null) {
      clearTimeout(this.reconnectTimer);
      this.reconnectTimer = null;
    }
    if (this.ws) {
      this.ws.close();
      this.ws = null;
    }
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
  const task = await request<DeviceUpdateTask | null>(
    deviceId ? `/api/devices/${encodeURIComponent(deviceId)}/update-task` : "/api/update-device/task",
  );
  return task && typeof task.id === "string" && deviceUpdateTaskStatuses.includes(task.status) ? task : null;
}

export function createDeviceUpdateTask(deviceId: string): Promise<DeviceUpdateTask> {
  return request(`/api/devices/${encodeURIComponent(deviceId)}/update-task`, { method: "POST" });
}

export function cancelDeviceUpdateTask(deviceId: string, id: string, endWaiting = false): Promise<void> {
  const query = endWaiting ? "?end_waiting=1" : "";
  return request(`/api/devices/${encodeURIComponent(deviceId)}/update-task/${encodeURIComponent(id)}${query}`, { method: "DELETE" });
}

export function reportDeviceUpdateTask(id: string, status: DeviceUpdateTask["status"], version = "", error = ""): Promise<void> {
  return request(`/api/update-device/task/${encodeURIComponent(id)}`, {
    method: "POST", body: JSON.stringify({ status, version, error }),
  });
}
