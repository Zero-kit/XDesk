// Uses the same Playwright setup and production CSS as device-card-ui.mjs.
import assert from "node:assert/strict";
import { createRequire } from "node:module";
import { readdirSync, readFileSync } from "node:fs";
import { build } from "esbuild";

const { chromium } = createRequire(import.meta.url)("playwright");
const assets = "../server/internal/webui/dist/assets/";
const css = readFileSync(assets + readdirSync(assets).find(name => /^index-.*\.css$/.test(name)), "utf8");
const fixture = await build({
  bundle: true, write: false, jsx: "automatic",
  define: { "process.env.NODE_ENV": '"production"', "import.meta.env": "{}" },
  stdin: { resolveDir: process.cwd(), loader: "jsx", contents: `
    import { createRoot } from "react-dom/client";
    import { DevicesPage } from "./src/pages/DevicesPage";
    import { UpdatePolicyContext } from "./src/hooks/useUpdatePolicies";
    import { setLanguage } from "./src/i18n";
    setLanguage("en-US");
    const devices = window.snapshot.devices.map(({device_id: id}) => ({
      id, name: id, os: "windows", version: "1.0.0", online: true, allow_remote_control: true,
      privacy_active: true, codecs: "",
    }));
    createRoot(document.querySelector("#root")).render(
      <UpdatePolicyContext.Provider value={{snapshot: window.snapshot, refresh() {}}}>
        <DevicesPage mode="web" serverVersion="1.2.3" devices={devices} />
      </UpdatePolicyContext.Provider>
    );
  ` },
});

const browser = await chromium.launch({ executablePath: process.env.CHROMIUM_PATH });
try {
  const page = await browser.newPage({ viewport: { width: 360, height: 740 }, reducedMotion: "reduce" });
  page.setDefaultTimeout(5000);
  const posted = [];
  const snapshot = { account_update_channel: "stable", devices: ["timeout", "pending", "stale", "fresh"].map(id => ({
    device_id: id, update_policy_epoch: id, update_channel_rev: 3, effective_update_channel: "stable",
    update_channel: "", update_channel_locked: false, reported_update_channel: "stable", reported_update_channel_rev: 3,
    reported_update_version: "1.0.0", reported_build_code: 0,
    latest_update_task_status: id === "timeout" ? "timed_out" : id === "pending" ? "pending" : "",
    latest_update_task_version: id === "pending" ? "1.2.3" : "",
  })) };
  await page.route("**/*", route => {
    const path = new URL(route.request().url()).pathname;
    if (path === "/") return route.fulfill({ contentType: "text/html", body: `<style>${css}</style><div id="root"></div>` });
    if (path === "/api/account/update-channel") return route.fulfill({ json: snapshot });
    const id = path.match(/^\/api\/devices\/(\w+)\/update-task$/)?.[1];
    if (!id) return route.abort();
    const post = route.request().method() === "POST";
    if (post) posted.push(id);
    if (id === "fresh" && !post) return route.fulfill({ contentType: "application/json", body: "null" });
    return route.fulfill({ status: post ? 201 : 200, json: {
      id: posted.includes(id) ? "new" : "old", device_id: id, target_version: "1.2.3", target_build_code: 0,
      status: posted.includes(id) || id === "pending" ? "pending" : "timed_out",
      error_message: id === "timeout" && !posted.includes(id) ? "Installer timeout " + "X".repeat(300) : "",
    } });
  });
  await page.goto("http://localhost/");
  await page.evaluate(data => { window.snapshot = data; }, snapshot);
  await page.addScriptTag({ content: fixture.outputFiles[0].text });
  const button = name => page.getByRole("button", { name, exact: true });
  const pending = page.locator('[data-preview-id="pending"]');
  await pending.getByText("v1.0.0", { exact: true }).waitFor();
  await pending.getByText("v1.2.3 · Waiting for an update check", { exact: true }).waitFor();
  await button("Update all (2)").click();
  await page.getByText(/Scheduled v1\.2\.3/).waitFor();
  await page.getByText(/Check the latest task/).waitFor();
  assert.deepEqual(posted, ["fresh"]);

  await button("Restart confirmation timed out").click();
  const taskFailure = page.getByRole("dialog").getByRole("alert").filter({ hasText: "Installer timeout" });
  assert.ok(await taskFailure.evaluate(el => el.scrollWidth <= el.clientWidth));
  await button("Retry update").click();
  await page.getByRole("dialog", { name: "Retry update" }).getByRole("button", { name: "Cancel" }).click();
  await button("Retry update").click();
  snapshot.devices[0].reported_update_version = "1.1.0";
  await button("Closed, refresh version").click();
  await page.getByText(/device reports v1\.1\.0/).waitFor();
  assert.deepEqual(posted, ["fresh"]);

  // A version change since the first review requires a separate click.
  snapshot.devices[0].reported_update_version = "1.1.1";
  await button("Schedule the latest version").click();
  await page.getByText(/device reports v1\.1\.1/).waitFor();
  assert.deepEqual(posted, ["fresh"]);
  await button("Schedule the latest version").click();
  await button("Cancel update task").waitFor();
  await taskFailure.waitFor({ state: "hidden" });
  assert.deepEqual(posted, ["fresh", "timeout"]);
  console.log("Passed batch filtering, stale status checks and confirmed timeout retry.");
} finally {
  await browser.close();
}
