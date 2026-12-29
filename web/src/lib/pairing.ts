import { accountSyncOwner } from "./accountSync";
import { getStoredToken, requestAccountPairing } from "./api";
import { importEndpoint, receiveAccountKey } from "./endpointKey.ts";
import { getServerBaseUrl, invokeTauriStrict, isTauriRuntime } from "./platform";

// Share a non-extractable key with stream and tool windows. The old manual
// pairing database is never queried, including after an upgrade or a failure.
function browserKey(scope: string, device: string, write?: CryptoKey) {
  return new Promise<CryptoKey | null>((resolve, reject) => {
    const open = indexedDB.open("xdesk-account-access", 1);
    open.onupgradeneeded = () => open.result.createObjectStore("controllers");
    open.onerror = () => reject(open.error);
    open.onblocked = () => reject(new Error("endpoint_pairing_unavailable"));
    open.onsuccess = () => {
      const db = open.result;
      try {
        const tx = db.transaction("controllers", write ? "readwrite" : "readonly");
        const store = tx.objectStore("controllers");
        const index = [scope, device];
        const read = write ? undefined : store.get(index);
        if (write) store.put(write, index);
        tx.oncomplete = () => resolve(read?.result ?? null);
        tx.onabort = () => reject(tx.error);
      } catch (error) { reject(error); }
      finally { db.close(); }
    };
  });
}

export async function controllerKey(deviceId: string) {
  const accountScope = accountSyncOwner();
  if (!accountScope || !deviceId || !globalThis.crypto?.subtle) throw new Error("endpoint_pairing_required");
  let key;
  if (isTauriRuntime()) {
    const value = await invokeTauriStrict<string | null>("controller_pairing", { accountScope, deviceId });
    if (value) key = await importEndpoint(value);
  } else {
    key = await browserKey(accountScope, deviceId);
  }
  if (!key || accountScope !== accountSyncOwner()) throw new Error("endpoint_pairing_required");
  return key;
}

export async function prepareConnection(deviceId: string) {
  const accountScope = accountSyncOwner();
  const token = getStoredToken();
  const server = getServerBaseUrl();
  const checkSession = () => {
    if (!accountScope || !token || accountScope !== accountSyncOwner() || token !== getStoredToken() || server !== getServerBaseUrl()) {
      throw new Error("account_changed");
    }
  };
  const key = await receiveAccountKey(deviceId, async publicKey => {
    checkSession();
    return (await requestAccountPairing(deviceId, publicKey)).sealed;
  });
  const imported = await importEndpoint(key);
  checkSession();
  if (isTauriRuntime()) {
    await invokeTauriStrict("endpoint_pairing", { accountScope, deviceId, key, action: "account" });
  } else {
    await browserKey(accountScope, deviceId, imported);
  }
  checkSession();
}

export function createInvitation(deviceId: string) {
  return invokeTauriStrict<string>("endpoint_pairing", { accountScope: accountSyncOwner(), deviceId, action: "invite" });
}
