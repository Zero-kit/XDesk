import { accountSyncOwner } from "./accountSync";
import { importEndpoint } from "./endpointKey.ts";
import { invokeTauriStrict, isTauriRuntime } from "./platform";

function browserKey(scope: string, device: string, write?: CryptoKey | null) {
  return new Promise<CryptoKey | null>((resolve, reject) => {
    const open = indexedDB.open("xdesk-pairings",1);
    open.onupgradeneeded = () => open.result.createObjectStore("controllers");
    open.onerror = () => reject(open.error);
    open.onblocked = () => reject(new Error("endpoint_pairing_unavailable"));
    open.onsuccess = () => {
      const db = open.result;
      try {
        const tx = db.transaction("controllers",write === undefined ? "readonly" : "readwrite");
        const store = tx.objectStore("controllers");
        const index = [scope,device];
        const request = write === undefined ? store.get(index) : write ? store.put(write,index) : store.delete(index);
        tx.oncomplete = () => resolve(write === undefined ? request.result ?? null : write);
        tx.onabort = () => reject(tx.error);
      } catch (e) { reject(e); }
      finally { db.close(); }
    };
  });
}

export async function controllerKey(deviceId: string) {
  const accountScope = accountSyncOwner();
  if (!accountScope || !deviceId || !globalThis.crypto?.subtle) throw new Error("endpoint_pairing_required");
  let key;
  if (isTauriRuntime()) {
    const value = await invokeTauriStrict<string|null>("controller_pairing",{accountScope,deviceId});
    if (value) key = await importEndpoint(value);
  } else {
    key = await browserKey(accountScope,deviceId);
  }
  if (!key || accountScope !== accountSyncOwner()) throw new Error("endpoint_pairing_required");
  return key;
}

export async function changePairing(deviceId: string, value: string | null) {
  const accountScope = accountSyncOwner();
  if (!accountScope || !deviceId) throw new Error("endpoint_pairing_invalid");
  const key = value === null ? null : await importEndpoint(value);
  if (accountScope !== accountSyncOwner()) throw new Error("endpoint_pairing_invalid");
  if (isTauriRuntime()) {
    await invokeTauriStrict("endpoint_pairing",{accountScope,deviceId,key:value,action:key ? "import" : "forget"});
  } else await browserKey(accountScope,deviceId,key);
}

export function localPairing(deviceId: string,action:"invite"|"rotate"|"show") {
  return invokeTauriStrict<string>("endpoint_pairing",{accountScope:accountSyncOwner(),deviceId,action});
}
