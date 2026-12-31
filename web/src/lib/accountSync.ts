const accountSyncEvent = "xdesk:account-sync";
type Value = string | boolean | number | null;
export type PreferenceFields = Record<string, Value>;
export type ForwardProtocol = "tcp" | "udp";

interface ForwardTemplate {
  protocol: ForwardProtocol;
  id: string;
  device_id: string;
  name: string;
  local_port: number;
  target_host: string;
  target_port: number;
  rev: number;
}
export interface AccountSnapshot {
  sync_rev: number;
  preferences: PreferenceFields;
  device_preferences: Array<PreferenceFields & { device_id: string }>;
  port_forward_rules?: ForwardTemplate[];
}
type TemplateWrite = (method: "POST" | "PATCH" | "DELETE", fields: PreferenceFields, id?: string) =>
  Promise<{ id: string; sync_rev: number }>;
type SyncAPI = {
  fetch: (signal?: AbortSignal) => Promise<AccountSnapshot>;
  patch: (fields: PreferenceFields, device?: string) => Promise<{ sync_rev: number }>;
  forward?: TemplateWrite;
};
type Change = { fields: PreferenceFields; device?: string; committed?: number };
type Session = {
  key: string;
  api: SyncAPI;
  confirmed: AccountSnapshot;
  serialized?: string;
  pending: Change[];
  known: number;
  loaded: boolean;
  fetching: boolean;
  refreshQueued: boolean;
  timer?: number;
  writes: Promise<void>;
  error: string;
  fetchError: string;
  retryDelay: number;
  retryAt: number;
  controller: AbortController;
};
let active: Session | undefined;
const empty = (): AccountSnapshot => ({ sync_rev: -1, preferences: {}, device_preferences: [] });
const publish = () => window.dispatchEvent(new Event(accountSyncEvent));
export function subscribeAccountSync(notify: () => void) {
  window.addEventListener(accountSyncEvent, notify);
  return () => window.removeEventListener(accountSyncEvent, notify);
}

function parseCache(raw: string | null): AccountSnapshot | undefined {
  try {
    const cached = JSON.parse(raw ?? "null") as AccountSnapshot | null;
    if (cached && Number.isSafeInteger(cached.sync_rev) && cached.sync_rev >= 0 &&
      cached.preferences && Array.isArray(cached.device_preferences) &&
      (cached.port_forward_rules === undefined || (Array.isArray(cached.port_forward_rules) &&
        cached.port_forward_rules.every(rule => rule?.protocol === "tcp" || rule?.protocol === "udp")))) return cached;
  } catch { /* Discard malformed snapshots. */ }
}

function readCache(key: string) {
  try {
    return localStorage.getItem(key);
  } catch { return null; }
}

export function openAccountSync(server: string, userId: string, api: SyncAPI) {
  const key = "xdesk.account-sync." + accountScope(server, userId);
  const raw = readCache(key);
  const cached = parseCache(raw);
  if (active) {
    window.clearTimeout(active.timer);
    active.controller.abort();
  }
  const current: Session = {
    key, api, confirmed: cached ?? empty(), serialized: cached ? raw ?? undefined : undefined,
    pending: [], known: cached?.sync_rev ?? -1,
    loaded: Boolean(cached), fetching: false, refreshQueued: false, writes: Promise.resolve(), error: "",
    fetchError: "", retryDelay: 0, retryAt: 0, controller: new AbortController(),
  };
  active = current;
  const onStorage = (event: StorageEvent) => {
    if (active !== current || event.key !== key) return;
    const raw = readCache(key);
    const next = parseCache(raw);
    if (next && next.sync_rev > current.confirmed.sync_rev) applySnapshot(current, next, raw ?? undefined);
  };
  window.addEventListener("storage", onStorage);
  publish();
  schedule(current);
  return () => {
    window.removeEventListener("storage", onStorage);
    window.clearTimeout(current.timer);
    current.controller.abort();
    if (active === current) {
      active = undefined;
      publish();
    }
  };
}

export const accountScope = (server: string, userId: string) => JSON.stringify([server.replace(/\/+$/, ""), userId]);

function applySnapshot(current: Session, next: AccountSnapshot, serialized = JSON.stringify(next), notify = false) {
  if (next.sync_rev < current.confirmed.sync_rev) return;
  const pending = current.pending.filter(change => change.committed === undefined || change.committed > next.sync_rev);
  // A cached snapshot from an older client may omit fields even at the same revision.
  if (!notify && next.sync_rev === current.confirmed.sync_rev && pending.length === current.pending.length &&
      current.serialized === serialized) return;
  current.serialized = serialized;
  current.confirmed = next;
  current.known = Math.max(current.known, next.sync_rev);
  current.pending = pending;
  current.loaded = true;
  publish();
}

function schedule(current: Session) {
  if (active !== current) return;
  if (current.fetching) {
    current.refreshQueued = true;
    return;
  }
  if (current.timer !== undefined) return;
  current.timer = window.setTimeout(() => {
    current.timer = undefined;
    void refresh(current);
  }, Math.max(80, current.retryAt - Date.now()));
}

async function refresh(current: Session) {
  if (active !== current || current.fetching) return;
  const wanted = current.known;
  current.fetching = true;
  current.refreshQueued = false;
  let retry = false;
  try {
    const next = await current.api.fetch(current.controller.signal);
    if (active !== current) return;
    const hadFetchError = Boolean(current.fetchError);
    current.fetchError = "";
    retry = next.sync_rev < wanted && wanted > current.confirmed.sync_rev;
    if (next.sync_rev < current.confirmed.sync_rev) {
      if (hadFetchError) publish();
      return;
    }
    const serialized = JSON.stringify(next);
    applySnapshot(current, next, serialized, hadFetchError);
    try {
      const raw = localStorage.getItem(current.key);
      if (raw !== serialized && (parseCache(raw)?.sync_rev ?? -1) <= next.sync_rev) {
        localStorage.setItem(current.key, serialized);
      }
    } catch { /* Keep the in-memory snapshot. */ }
  } catch (error) {
    if (active !== current) return;
    retry = true;
    current.fetchError = error instanceof Error ? error.message : String(error);
    current.loaded = true;
    publish();
  } finally {
    current.fetching = false;
    current.retryDelay = retry ? Math.min(30_000, current.retryDelay ? current.retryDelay * 2 : 1000) : 0;
    current.retryAt = Date.now() + current.retryDelay;
    if (retry || current.refreshQueued || current.known > current.confirmed.sync_rev) schedule(current);
  }
}

export function refreshAccountSync(revision?: number) {
  if (!active) return;
  if (revision !== undefined) {
    if (revision <= active.confirmed.sync_rev) return;
    active.known = Math.max(active.known, revision);
    if (active.fetching) return;
  }
  schedule(active);
}

export async function fetchCurrentAccountSnapshot() {
  const current = active;
  if (!current) throw new Error("forward_snapshot_unavailable");
  const next = await current.api.fetch(current.controller.signal);
  if (active !== current) throw new Error("forward_snapshot_unavailable");
  if (next.sync_rev >= current.confirmed.sync_rev) applySnapshot(current, next);
  return current.confirmed;
}

export const accountSyncActive = () => active !== undefined;
export const accountSyncLoaded = () => active?.loaded ?? false;
export const accountSyncError = () => active?.error || active?.fetchError || "";
export const accountSyncRevision = () => active?.confirmed.sync_rev ?? -1;
export const accountSyncOwner = () => active?.key.slice("xdesk.account-sync.".length) ?? "";
export const forwardTemplates = () => active?.confirmed.port_forward_rules;

export async function writeForwardTemplate(method: "POST" | "PATCH" | "DELETE", fields: PreferenceFields, id?: string) {
  const current = active;
  if (!current?.api.forward) throw new Error("port_forward_helper_missing");
  let result: Awaited<ReturnType<TemplateWrite>>;
  try {
    result = await current.api.forward(method, fields, id);
  } catch (error) {
    if (active === current) schedule(current);
    throw error;
  }
  if (current !== active) throw new Error("port_forward_helper_missing");
  if (current.confirmed.sync_rev >= result.sync_rev) return result;
  const ready = new Promise<void>((resolve, reject) => {
    const finish = (error?: Error) => {
      window.clearTimeout(timeout);
      unsubscribe();
      if (error) reject(error);
      else resolve();
    };
    const unsubscribe = subscribeAccountSync(() => {
      if (current !== active) finish(new Error("port_forward_helper_missing"));
      else if (current.confirmed.sync_rev >= result.sync_rev) finish();
    });
    const timeout = window.setTimeout(() => finish(new Error("forward_snapshot_unavailable")), 12_000);
  });
  refreshAccountSync(result.sync_rev);
  await ready;
  return result;
}

export function accountPreferenceFields(): PreferenceFields {
  if (!active) return {};
  return Object.assign({}, active.confirmed.preferences,
    ...active.pending.filter(change => !change.device).map(change => change.fields));
}

export function accountDeviceFields(): Record<string, PreferenceFields> {
  if (!active) return {};
  const devices: Record<string, PreferenceFields> = Object.create(null);
  for (const row of active.confirmed.device_preferences) devices[row.device_id] = row;
  for (const change of active.pending) {
    if (change.device) devices[change.device] = { ...devices[change.device], ...change.fields };
  }
  return devices;
}

export function updateAccountSync(fields: PreferenceFields, device?: string) {
  const current = active;
  if (!current || Object.keys(fields).length === 0) return;
  const change: Change = { fields, device };
  current.error = "";
  current.pending.push(change);
  publish();
  current.writes = current.writes.then(async () => {
    if (active !== current) return;
    try {
      const response = await current.api.patch(fields, device);
      if (active !== current) return;
      change.committed = response.sync_rev;
      current.known = Math.max(current.known, response.sync_rev);
      if (current.confirmed.sync_rev >= response.sync_rev) applySnapshot(current, current.confirmed);
      else schedule(current);
    } catch (error) {
      if (active !== current) return;
      current.pending = current.pending.filter(pending => pending !== change);
      current.error = error instanceof Error ? error.message : String(error);
      publish();
    }
  });
}
