import assert from "node:assert/strict";
import { test } from "node:test";
import { setTimeout as wait } from "node:timers/promises";
import {
  accountPreferenceFields, accountScope, accountSyncError, accountSyncRevision, forwardTemplates, openAccountSync,
  refreshAccountSync, subscribeAccountSync, updateAccountSync,
} from "../src/lib/accountSync.ts";
import { loadControllerPrefs, saveControllerPrefs } from "../src/lib/prefs.ts";

const values = new Map();
globalThis.localStorage = {
  getItem: key => values.get(key) ?? null,
  setItem: (key, value) => values.set(key, value),
};
globalThis.window = Object.assign(new EventTarget(), { setTimeout, clearTimeout });
const snapshot = (sync_rev, preferences = {}) => ({ sync_rev, preferences, device_preferences: [] });

async function until(predicate) {
  const end = Date.now() + 2500;
  while (!predicate()) {
    assert.ok(Date.now() < end, "account synchronization did not settle");
    await wait(10);
  }
}

test("forward rules cached before the protocol migration are fetched before use", async () => {
  const server = "https://desk.example";
  const user = "migrated";
  const key = "xdesk.account-sync." + accountScope(server, user);
  values.set(key, JSON.stringify({ ...snapshot(7), port_forward_rules: [{ id: "existing" }] }));
  const close = openAccountSync(server, user, {
    fetch: async () => ({ ...snapshot(8), port_forward_rules: [{ id: "existing", protocol: "tcp" }] }),
    patch: async () => ({ sync_rev: 9 }),
  });
  try {
    assert.equal(forwardTemplates(), undefined);
    await until(() => accountSyncRevision() === 8);
    assert.deepEqual(forwardTemplates(), [{ id: "existing", protocol: "tcp" }]);
  } finally {
    close();
    values.delete(key);
  }
});

test("an initial fetch failure surfaces an error and retries without a focus event", async () => {
  let attempts = 0;
  const close = openAccountSync("https://retry.example", "alice", {
    fetch: async () => {
      if (++attempts === 1) throw new Error("offline");
      return snapshot(3, { theme: "dark" });
    },
    patch: async () => ({ sync_rev: 4 }),
  });
  try {
    await until(() => accountSyncError() === "offline");
    assert.equal(attempts, 1);
    await until(() => accountSyncRevision() === 3);
    assert.equal(accountSyncError(), "");
    assert.equal(accountPreferenceFields().theme, "dark");
    assert.equal(attempts, 2);
  } finally { close(); }
});

test("a PATCH receipt does not skip a newer account snapshot", async () => {
  let data = snapshot(10, { theme: "dark", quality: "balanced" });
  const close = openAccountSync("https://desk.example/", "alice", {
    fetch: async () => data,
    patch: async () => {
      data = snapshot(12, { theme: "light", quality: "original" });
      return { sync_rev: 12 };
    },
  });
  try {
    await until(() => accountSyncRevision() === 10);
    updateAccountSync({ theme: "light" });
    assert.equal(accountPreferenceFields().theme, "light");
    assert.equal(accountSyncRevision(), 10);
    await until(() => accountSyncRevision() === 12);
    assert.deepEqual(accountPreferenceFields(), { theme: "light", quality: "original" });
  } finally { close(); }
});

test("failed edits roll back without erasing a remote field", async () => {
  let data = snapshot(0, { theme: "dark", quality: "balanced" });
  let fail;
  const close = openAccountSync("https://desk.example", "bob", {
    fetch: async () => data,
    patch: () => new Promise((_, reject) => { fail = reject; }),
  });
  try {
    await until(() => accountSyncRevision() === 0);
    updateAccountSync({ theme: "light" });
    data = snapshot(1, { theme: "dark", quality: "original" });
    refreshAccountSync(1);
    await until(() => accountSyncRevision() === 1 && fail);
    assert.deepEqual(accountPreferenceFields(), { theme: "light", quality: "original" });
    fail(new Error("offline"));
    await until(() => accountSyncError() === "offline");
    assert.deepEqual(accountPreferenceFields(), { theme: "dark", quality: "original" });
  } finally { close(); }
});

test("saving an older settings view only writes the field the user changed", async () => {
  let data = snapshot(1, { quality: "balanced", default_audio_on: true });
  let sent;
  const close = openAccountSync("https://desk.example", "stale-settings", {
    fetch: async () => data,
    patch: async fields => {
      sent = fields;
      data = snapshot(3, { ...data.preferences, ...fields });
      return { sync_rev: 3 };
    },
  });
  try {
    await until(() => accountSyncRevision() === 1);
    const shown = loadControllerPrefs();
    data = snapshot(2, { quality: "original", default_audio_on: true });
    refreshAccountSync(2);
    await until(() => accountSyncRevision() === 2);
    saveControllerPrefs(shown, { ...shown, defaultAudioOn: false });
    await until(() => accountSyncRevision() === 3);
    assert.deepEqual(sent, { default_audio_on: false });
    assert.deepEqual(accountPreferenceFields(), { quality: "original", default_audio_on: false });
  } finally { close(); }
});

test("a response from a former server or account cannot populate the current cache", async () => {
  let resolveOld;
  const closeOld = openAccountSync("https://one.example", "alice", {
    fetch: () => new Promise(resolve => { resolveOld = resolve; }),
    patch: async () => ({ sync_rev: 1 }),
  });
  await until(() => resolveOld);
  closeOld();
  const closeNew = openAccountSync("https://two.example", "alice", {
    fetch: async () => snapshot(1, { theme: "light" }),
    patch: async () => ({ sync_rev: 2 }),
  });
  try {
    resolveOld(snapshot(30, { theme: "dark" }));
    await until(() => accountSyncRevision() === 1);
    assert.equal(accountPreferenceFields().theme, "light");
  } finally { closeNew(); }
});

test("concurrent unversioned refreshes coalesce and unchanged snapshots stay silent", async () => {
  let resolveFirst;
  let requests = 0;
  const close = openAccountSync("https://desk.example", "coalesce", {
    fetch: async () => ++requests === 1 ? new Promise(resolve => { resolveFirst = resolve; }) : snapshot(3),
    patch: async () => ({ sync_rev: 4 }),
  });
  let updates = 0;
  const unsubscribe = subscribeAccountSync(() => updates++);
  try {
    await until(() => resolveFirst);
    for (let i = 0; i < 10; i++) refreshAccountSync();
    await wait(110);
    resolveFirst(snapshot(3));
    await until(() => requests === 2);
    await wait(100);
    assert.equal(requests, 2);
    assert.equal(updates, 1);
  } finally {
    unsubscribe();
    close();
  }
});

test("retry a snapshot lagging behind a known revision without another notification", async () => {
  let requests = 0;
  const close = openAccountSync("https://desk.example", "lagging", {
    fetch: async () => snapshot(++requests < 3 ? 1 : 2),
    patch: async () => ({ sync_rev: 2 }),
  });
  try {
    await until(() => accountSyncRevision() === 1);
    refreshAccountSync(2);
    await until(() => accountSyncRevision() === 2);
    assert.equal(requests, 3);
  } finally { close(); }
});
