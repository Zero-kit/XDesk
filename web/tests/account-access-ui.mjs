// Run the built app with an isolated host fixture, initially without a saved key.
import assert from "node:assert/strict";
import { randomBytes } from "node:crypto";
import { join } from "node:path";
import { sealAccountKey } from "./account-fixture.mjs";
import { launchBrowser } from "./ui-fixture.mjs";
import { APP_VERSION, DEFAULT_SERVER_URL } from "../src/lib/product.ts";
import { DEFAULT_HOST_CONFIG } from "../src/lib/prefs.ts";

const browser = await launchBrowser();
try {
  for (const desktop of [false, true]) {
    const page = await browser.newPage({ locale: "en-US", reducedMotion: "reduce" });
    page.setDefaultTimeout(7000);
    const errors = [];
    page.on("pageerror", error => errors.push(error.message));
    await page.addInitScript(({ desktop, defaults }) => {
      localStorage.setItem("xdesk_auth_token", "fixture");
      window.connections = [];
      window.open = url => { window.connections.push(url); return {}; };
      if (!desktop) return;
      window.__TAURI_INTERNALS__ = { async invoke(command, args) {
        if (command === "get_host_config") return { ...defaults, desktop_role: "controller" };
        if (command === "local_device_identity") return { id: "controller", credential: "fixture" };
        if (command === "endpoint_pairing") window.imported = args;
        if (command === "port_forward_request") return [];
        if (command === "open_native_viewer") {
          window.connections.push(args.request);
          return true;
        }
        return null;
      } };
    }, { desktop, defaults: DEFAULT_HOST_CONFIG });
    const host = { id: "target", name: "Studio", os: "windows", codecs: "", online: true, allow_remote_control: true };
    const api = {
      "/api/health": { status: "ok", initialized: true, version: APP_VERSION },
      "/api/auth/me": { user: { id: "alice", username: "demo" } },
      "/api/devices": { devices: [host] },
      "/api/devices/register": { device: { id: "controller", allow_remote_control: false } },
      "/api/account/sync": { sync_rev: 0, preferences: { onboarding_completed: true, language: "en" }, device_preferences: [] },
      "/api/account/update-channel": { account_update_channel: "stable", devices: [] },
    };
    const publicKeys = new Set();
    let secret, outcome = "success";
    await page.route("**/*", async route => {
      const req = route.request();
      const { pathname } = new URL(req.url());
      assert.ok(!req.url().includes(secret) && !req.postData()?.includes(secret));
      if (pathname === "/api/devices/target/account-pairing") {
        assert.equal(req.method(), "POST");
        assert.equal(req.headers().authorization, "Bearer fixture");
        const { public_key } = req.postDataJSON();
        assert.deepEqual(req.postDataJSON(), { public_key });
        assert.ok(!publicKeys.has(public_key));
        publicKeys.add(public_key);
        if (typeof outcome === "number") return route.fulfill({ status: outcome, json: { error: "legacy" } });
        if (outcome === "denied") return route.fulfill({ status: 403, json: { error: "host_remote_control_disabled" } });
        if (outcome === "malformed") return route.fulfill({ json: {} });
        return route.fulfill({ json: sealAccountKey(public_key, outcome === "wrong" ? "other" : host.id, secret) });
      }
      if (pathname.startsWith("/api/")) return route.fulfill({ json: api[pathname] ?? {} });
      return route.fulfill({ path: join("../server/internal/webui/dist", pathname === "/" ? "index.html" : pathname) });
    });
    await page.goto("https://desk.test/");
    const connect = page.getByRole("button", { name: "Connect · Studio" });
    const scope = JSON.stringify([desktop ? DEFAULT_SERVER_URL : "https://desk.test", "alice"]);
    for (let i = 1; i <= 2; i++) {
      secret = "xdp1_" + randomBytes(32).toString("base64url");
      await connect.click();
      await page.waitForFunction(n => window.connections.length === n, i);
      assert.equal(await page.getByRole("dialog").count(), 0);
      assert.ok(!await page.evaluate(() => JSON.stringify(localStorage).includes("xdp1_")));
      if (desktop) {
        const imported = await page.evaluate(() => window.imported);
        assert.deepEqual(imported, { deviceId: host.id, accountScope: scope, action: "account", key: secret });
        assert.equal(await page.evaluate(() => window.connections.at(-1).deviceId), host.id);
      } else {
        const stored = await page.evaluate(scope => new Promise(resolve => {
          const db = indexedDB.open("xdesk-account-access", 1);
          db.onsuccess = () => {
            const read = db.result.transaction("controllers").objectStore("controllers").get([scope,"target"]);
            read.onsuccess = () => resolve([read.result?.algorithm?.name, read.result?.extractable]);
          };
        }), scope);
        assert.deepEqual(stored, ["HKDF", false]);
        assert.match(await page.evaluate(() => window.connections.at(-1)), /stream=target/);
      }
    }
    outcome = "denied";
    await connect.click();
    await page.getByText("The target device does not allow remote access").waitFor();
    for (outcome of ["wrong", "malformed", 404, 405, 409, 426]) {
      const response = page.waitForResponse(r => r.url().endsWith("/account-pairing"));
      await connect.click();
      await response;
      await page.getByText(typeof outcome === "number" ? /Update the server and both clients/ : /Could not verify the device/).waitFor();
      assert.equal(await page.getByRole("dialog").count(), 0);
      assert.equal(await page.evaluate(() => window.connections.length), 2, "a prior grant cannot bypass a failed check");
    }
    assert.deepEqual(errors, []);
    await page.close();
  }
  console.log("Account access, automatic rotation, denial, device binding and rejection of legacy endpoints passed.");
} finally {
  await browser.close();
}
