// Uses the same Playwright setup and production CSS as device-card-ui.mjs.
import assert from "node:assert/strict";
import { buildFixture, launchBrowser, productionCSS } from "./ui-fixture.mjs";

const css = productionCSS();
const fixture = await buildFixture(`
    import { createRoot } from "react-dom/client";
    import { DevicesPage } from "./src/pages/DevicesPage";
    import { UpdatePolicyContext } from "./src/hooks/useUpdatePolicies";
    import { useRemoteDesktopUpdate } from "./src/hooks/useRemoteDesktopUpdate";
    import { setLanguage } from "./src/i18n";
    setLanguage("en-US");
    const devices = window.snapshot.devices.map(({device_id: id}) => ({
      id, name: id, os: id === "phone" ? "android" : "windows", version: id === "history" ? "0.6.3-dev.10" : "1.0.0", online: id !== "history", allow_remote_control: true,
      privacy_active: true, codecs: "",
    }));
    function ReceivingDevice() {
      useRemoteDesktopUpdate(window.snapshot.devices[0], "stable", true);
      return null;
    }
    createRoot(document.querySelector("#root")).render(location.search === "?receipt" ? <ReceivingDevice /> : (
      <UpdatePolicyContext.Provider value={{snapshot: window.snapshot, refresh() {}}}>
        <DevicesPage mode="web" serverVersion="1.2.3" devices={devices} />
      </UpdatePolicyContext.Provider>
    ));
  `);

const browser = await launchBrowser();
try {
  const page = await browser.newPage({ viewport: { width: 360, height: 740 }, reducedMotion: "reduce" });
  page.setDefaultTimeout(5000);
  const posted = [];
  const snapshot = { account_update_channel: "stable", devices: ["timeout", "pending", "stale", "fresh", "history", "phone"].map(id => ({
    device_id: id, update_policy_epoch: id, update_channel_rev: 3, effective_update_channel: "stable",
    update_channel: "", update_channel_locked: false, reported_update_channel: "stable", reported_update_channel_rev: 3,
    reported_update_version: "1.0.0", reported_build_code: id === "phone" ? 47 : 0,
    latest_update_task_status: id === "history" ? "satisfied" : ["timeout", "phone"].includes(id) ? "timed_out" : id === "pending" ? "pending" : "",
    latest_update_task_version: id === "history" ? "0.6.3-dev.9" : id === "pending" ? "1.2.3" : "",
  })) };
  let previousStatus = "satisfied";
  await page.route("**/*", route => {
    const path = new URL(route.request().url()).pathname;
    if (path === "/") return route.fulfill({ contentType: "text/html", body: `<style>${css}</style><div id="root"></div>` });
    if (path === "/api/account/update-channel") return route.fulfill({ json: snapshot });
    const id = path.match(/^\/api\/devices\/(\w+)\/update-task$/)?.[1];
    if (!id) return route.abort();
    const post = route.request().method() === "POST";
    if (post) posted.push(id);
    if (id === "history") return route.fulfill({ json: {
      id: "history-task", device_id: id, target_version: "0.6.3-dev.9", status: previousStatus,
    } });
    if (id === "fresh" && !post) return route.fulfill({ contentType: "application/json", body: "null" });
    return route.fulfill({ status: post ? 201 : 200, json: {
      id: posted.includes(id) ? "new" : "old", device_id: id, target_version: "1.2.3", target_build_code: id === "phone" ? 49 : 0,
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

  const openTimeout = id => page.locator(`[data-preview-id="${id}"]`).getByRole("button", { name: "Restart confirmation timed out" }).click();
  const comparison = page.getByRole("dialog", { name: "Update channel" }).locator("dl");
  await openTimeout("timeout");
  const taskFailure = page.getByRole("dialog").getByRole("alert").filter({ hasText: "Installer timeout" });
  assert.ok(await taskFailure.evaluate(el => el.scrollWidth <= el.clientWidth));
  await button("Retry update").click();
  await page.getByRole("dialog", { name: "Retry update" }).getByRole("button", { name: "Cancel" }).click();
  await button("Retry update").click();
  snapshot.devices[0].reported_update_version = "1.1.0";
  await button("Closed, refresh version").click();
  await comparison.getByText("v1.1.0").waitFor();
  assert.deepEqual(await comparison.locator("dt").allTextContents(), ["Reported version", "Previous target"]);
  assert.deepEqual(await comparison.locator("dd").allTextContents(), ["v1.1.0", "v1.2.3"]);
  await page.getByText(/current channel may interrupt the connection/).waitFor();
  assert.deepEqual(posted, ["fresh"]);

  // A version change since the first review requires a separate click.
  snapshot.devices[0].reported_update_version = "1.1.1";
  await button("Schedule the latest version").click();
  await comparison.getByText("v1.1.1").waitFor();
  assert.deepEqual(posted, ["fresh"]);
  await button("Schedule the latest version").click();
  await button("Cancel update task").waitFor();
  await taskFailure.waitFor({ state: "hidden" });
  assert.deepEqual(posted, ["fresh", "timeout"]);
  await page.keyboard.press("Escape");
  // Keep Android build numbers visible, including when the version itself is unchanged.
  const phone = snapshot.devices.find(d => d.device_id === "phone");
  await openTimeout("phone");
  await button("Retry update").click();
  await button("Closed, refresh version").click();
  await comparison.getByText("Build 47").waitFor();
  assert.deepEqual(await comparison.locator("dd").allTextContents(), ["v1.0.0", "Build 47", "v1.2.3", "Build 49"]);
  phone.reported_update_version = "1.2.3";
  phone.reported_build_code = 48;
  await button("Schedule the latest version").click();
  await comparison.getByText("48", { exact: true }).waitFor();
  assert.deepEqual(await comparison.locator("dt").allTextContents(), ["Reported build", "Previous target build"]);
  assert.deepEqual(await comparison.locator("dd").allTextContents(), ["48", "49"]);
  assert.equal((await page.getByRole("dialog").innerText()).match(/v1\.2\.3/g)?.length, 1);
  // A wider system font can wrap just the longer label. Keep both build numbers aligned.
  for (const [width, letterSpacing] of [[320, "normal"], [360, "normal"], [360, "0.075em"]]) {
    await page.setViewportSize({ width, height: 740 });
    await comparison.evaluate((el, spacing) => { el.style.letterSpacing = spacing; }, letterSpacing);
    assert.deepEqual(await comparison.evaluate(el => {
      const [reported, previous] = el.children;
      const [current, target] = el.querySelectorAll("dd");
      return {
        fits: el.scrollWidth <= el.clientWidth,
        stacked: previous.offsetTop > reported.offsetTop,
        aligned: current.offsetTop === target.offsetTop,
      };
    }), { fits: true, stacked: width === 320, aligned: width === 360 });
  }
  phone.reported_build_code = 49;
  await button("Schedule the latest version").click();
  await page.getByText(/No retry is needed/).waitFor();
  assert.deepEqual(await comparison.locator("dd").allTextContents(), ["49", "49"]);
  assert.deepEqual(posted, ["fresh", "timeout"]);
  await page.keyboard.press("Escape");
  const history = page.locator('[data-preview-id="history"]');
  await history.getByText("v0.6.3-dev.10", { exact: true }).waitFor();
  assert.equal(await history.getByText(/dev.9/).count(), 0);
  await history.getByRole("button", {name: "Device actions"}).click();
  await page.getByRole("menuitem", {name: "Update channel"}).click();
  const dialog = page.getByRole("dialog", {name: "Update channel"});
  await dialog.getByText("Previous update result").waitFor();
  await dialog.getByText(/dev.9 · Version already installed/).waitFor();
  previousStatus = "pending";
  await page.evaluate(() => window.dispatchEvent(new Event("xdesk:update-task")));
  await dialog.getByText(/dev.9 · Waiting for an update check/).waitFor({timeout: 2000});
  assert.equal(await dialog.getByText("Previous update result").count(), 0);
  console.log("Passed task history, push refresh, batch filtering and confirmed timeout retry.");

  for (const claimAlreadyReceived of [false, true]) {
    const receiver = await browser.newPage({ userAgent: "Windows NT 10.0" });
    await receiver.addInitScript(() => localStorage.setItem("xdesk_auth_token", "fixture"));
    const url = "https://example.test/XDesk-setup.exe";
    const task = { id: "a".repeat(32), device_id: snapshot.devices[0].device_id, policy_rev: 3,
      channel: "stable", target_version: "99.0.0", status: "pending", asset_url: url, asset_sha256: "b".repeat(64) };
    let reads = 0;
    const reported = [];
    let rechecked;
    const checkComplete = new Promise(resolve => { rechecked = resolve; });
    await receiver.route("**/*", route => {
      const path = new URL(route.request().url()).pathname;
      if (path === "/") return route.fulfill({ contentType: "text/html", body: '<div id="root"></div>' });
      if (path === "/api/update-device/task") {
        if (++reads === (claimAlreadyReceived ? 3 : 2)) rechecked();
        return route.fulfill({ json: { ...task, status: claimAlreadyReceived && reads > 1 ? "downloading" : "pending" } });
      }
      if (path === `/api/update-device/task/${task.id}`) {
        reported.push(route.request().postDataJSON());
        return route.fulfill({ status: 204 });
      }
      return route.abort();
    });
    await receiver.goto("http://localhost:8080/?receipt");
    await receiver.evaluate(({ snapshot, url }) => {
      window.snapshot = snapshot;
      window.__TAURI_INTERNALS__ = { invoke: async command => {
        if (command === "check_update") {
          const updated_at = "2026-12-28T00:00:00Z";
          return { tag_name: "v99.0.0", assets: [
            { name: "XDesk-setup.exe", download_url: url, updated_at },
            { name: "SHA256SUMS-windows.txt", updated_at },
          ] };
        }
        if (command === "install_update") throw new Error("update_task_server_connection_failed");
      } };
    }, { snapshot, url });
    const receipt = claimAlreadyReceived ? undefined : receiver.waitForResponse(r => new URL(r.url()).pathname.endsWith(task.id));
    await receiver.addScriptTag({ content: fixture.outputFiles[0].text });
    await Promise.race([checkComplete, receiver.waitForTimeout(10000).then(() => { throw Error("Task was not rechecked"); })]);
    if (receipt) await receipt;
    assert.deepEqual(reported, claimAlreadyReceived ? [] : [
      { status: "failed", version: "", error: "update_task_server_connection_failed" },
    ]);
    await receiver.close();
  }
  console.log("Passed installer connection error reporting and concurrent claim protection.");
} finally {
  await browser.close();
}
