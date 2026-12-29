// Optional browser regression against the production build with local fixtures only.
import { APP_VERSION, GITHUB_REPO } from "../src/lib/product.ts";
import assert from "node:assert/strict";
import { sealAccountKey } from "./account-fixture.mjs";
import { launchBrowser } from "./ui-fixture.mjs";
import { readFile } from "node:fs/promises";
import { join } from "node:path";

const browser = await launchBrowser();
try {
  const page = await browser.newPage({ reducedMotion: "reduce", locale: "en-US" });
  page.setDefaultTimeout(4000);
  const now = Math.floor(Date.now() / 1000);
  const data = {
    "/api/auth/ws-ticket": { ticket: "local-fixture" },
    "/api/health": { status: "ok", initialized: true, registration_open: true, version: APP_VERSION,
      revision: "ab".repeat(32), build_sha256: "01234567".repeat(8), schema_version: 8 },
    "/api/account/sync": { sync_rev: 0, preferences: { onboarding_completed: true, language: "zh", stream_hint_seen: true }, device_preferences: [] },
    "/api/auth/me": { user: { id: "1", username: "demo", is_admin: true } },
    "/api/admin/settings": { total_users: 1, stun_url: "", turn_url: "", turn_user: "", turn_pass: "" },
    "/api/admin/users": { users: [{ id: "1", username: "demo", is_admin: true }] },
    "/api/devices": { devices: [
      { id: "work", name: "Office", os: "darwin", group_name: "ALL", online: true, privacy_active: false, allow_remote_control: true, codecs: "h264", resolution: "1920x1080", version: APP_VERSION },
    ] },
    "/api/account/update-channel": { account_update_channel: "stable", devices: [
      { device_id: "work", update_channel: "", update_channel_locked: false, update_channel_rev: 0, effective_update_channel: "stable", reported_update_channel_rev: null },
    ] },
    "/api/audit-logs": { more: true, logs: [
      { id: 11, created_at: now, action: "sample", detail: "Audit test detail", device_name: "Office", device_id: "work" },
    ] },
    "/api/auth/sessions": {
      current_session_id: "2",
      sessions: [
        { id: "3", device_name: "Android (2211133C)", user_agent: "XDesk Android 15", last_seen_at: now - 7200 },
        { id: "1", device_name: "ONEXPLAYER", user_agent: "ONEXPLAYER · Windows (x86_64)", last_seen_at: now },
        { id: "2", device_name: "Edge · macOS", user_agent: "Mozilla/5.0 (Macintosh; Intel Mac OS X) Chrome/135 Safari/537 Edg/135", last_seen_at: now },
      ],
    },
  };
  let statusSocket;
  let deviceReads = 0;
  await page.routeWebSocket(/\/ws\?/, socket => {
    statusSocket = socket;
    socket.send(JSON.stringify({ type: "ws.ready", to: "peer" }));
  });
  await page.route("**/*", route => {
    const { origin, pathname } = new URL(route.request().url());
    if (origin === `https://${GITHUB_REPO.split("/")[0].toLowerCase()}.github.io`) {
      return route.fulfill({ json: { schema: 1, releases: [] } });
    }
    if (origin !== "http://localhost") return route.abort();
    if (pathname === "/api/audit-logs" && new URL(route.request().url()).search === `?before=${now}&id=11`) {
      return route.fulfill({ json: { more: false, logs: [
        { id: 10, created_at: now, action: "port_forward.enable", device_id: "lab-42", device_name: "Office",
          source_device: " =1+2", remote_ip: "::1", detail: JSON.stringify({ target_host: "2001:db8::1", target_port: 1234 }) },
      ] } });
    }
    if (pathname === "/api/devices") deviceReads++;
    if (pathname === "/api/devices/phone/account-pairing") {
      return route.fulfill({ json: sealAccountKey(route.request().postDataJSON().public_key, "phone") });
    }
    if (pathname === "/api/devices/work/preview") {
      return new URL(route.request().url()).searchParams.has("refresh")
        ? route.fulfill({ path: "public/favicon.png" })
        : route.fulfill({ status: 204 });
    }
    if (pathname === "/api/devices/work/update-task" && route.request().method() === "POST") {
      return route.fulfill({ status: 201, json: { id: "fixture", device_id: "work", status: "pending", target_version: "1.2.3" } });
    }
    if (pathname === "/api/devices/work" && route.request().method() === "PATCH") {
      const device = Object.assign(data["/api/devices"].devices[0], route.request().postDataJSON());
      return route.fulfill({ json: { device } });
    }
    if (pathname === "/api/account/preferences" && route.request().method() === "PATCH") {
      const snapshot = data["/api/account/sync"];
      Object.assign(snapshot.preferences, route.request().postDataJSON());
      return route.fulfill({ json: { sync_rev: ++snapshot.sync_rev } });
    }
    if (pathname.startsWith("/api/")) return route.fulfill({ json: data[pathname] || {} });
    return route.fulfill({ path: join("../server/internal/webui/dist", pathname === "/" ? "index.html" : pathname) });
  });
  await page.goto("http://localhost/");
  const trigger = page.locator('button[aria-haspopup="menu"]').filter({ has: page.locator("svg.lucide-languages") });
  const menu = page.getByRole("menu");
  const theme = page.getByRole("radiogroup", { name: "Theme", exact: true });
  const dark = theme.getByRole("radio", { name: "Dark" });
  await theme.getByRole("radio", { name: "Light" }).click();
  await page.keyboard.press("ArrowRight");
  assert.equal(await dark.getAttribute("aria-checked"), "true");
  assert.equal(await dark.getAttribute("data-tip"), "Dark");
  assert.ok(await dark.evaluate(el => el === document.activeElement));
  assert.equal(await theme.locator('[tabindex="0"]').count(), 1);
  await trigger.click();
  assert.equal(await menu.getByRole("menuitemradio").count(), 3);
  assert.ok(await menu.evaluate(el => parseInt(getComputedStyle(el).backgroundColor.match(/\d+/)[0]) < 100));
  await page.keyboard.press("ArrowDown");
  await page.waitForFunction(el => document.activeElement === el, await menu.getByRole("menuitemradio").nth(1).elementHandle());
  await page.keyboard.press("Enter");
  await page.locator('html[lang="zh-CN"]').waitFor();
  assert.equal(await menu.count(), 0);
  await page.evaluate(() => localStorage.setItem("xdesk_auth_token", "local-fixture"));
  await page.reload();
  async function checkDeviceActions(...names) {
    for (const name of names) {
      const button = page.getByRole("button", { name, exact: true });
      await button.hover();
      await page.waitForTimeout(320);
      assert.equal(await page.getByRole("tooltip").count(), 0, name);
      assert.equal(await button.getAttribute("aria-label"), name);
    }
  }
  await checkDeviceActions("文件管理", "远程终端");
  await page.getByText("暂无预览，仍可连接").waitFor();
  await page.getByRole("button", { name: "刷新预览画面" }).click();
  const blobURL = await page.locator('article img[src^="blob:"]').first().getAttribute("src");
  const privacyStatus = active => {
    data["/api/devices"].devices[0].privacy_active = active;
    statusSocket.send(JSON.stringify({ type: "device.status", device_id: "work", privacy_active: active }));
  };
  const beforeStatus = deviceReads;
  for (let n = 0; n < 8; n++) privacyStatus(true);
  await page.getByText("隐私模式已隐藏预览").waitFor();
  await page.waitForFunction(url => fetch(url).then(() => false, () => true), blobURL);
  assert.equal(await page.locator("article img[src^='blob:'], .preview-refresh").count(), 0);
  await page.waitForTimeout(250);
  assert.equal(deviceReads, beforeStatus + 1);
  privacyStatus(false);
  await page.getByText("暂无预览，仍可连接").waitFor();
  const failRead = route => route.fulfill({ status: 503, json: { error: "db_error" } });
  await page.route("**/api/devices", failRead, { times: 1 });
  privacyStatus(false);
  const staleDevices = page.getByRole("alert").filter({ hasText: "设备刷新失败" });
  await staleDevices.waitFor();
  assert.ok(await page.locator("article").getByText("Office", { exact: true }).isVisible());
  await page.getByRole("button", { name: "重试", exact: true }).click();
  await staleDevices.waitFor({ state: "detached" });
  await page.locator("nav").getByText("账号与安全").click();
  const sessionsGate = Promise.withResolvers();
  await page.route("**/api/auth/sessions", async route => {
    await sessionsGate.promise;
    await failRead(route);
  }, { times: 1 });
  await page.getByRole("tab", { name: "会话与安全" }).click();
  const loadingSessions = page.getByRole("status").filter({ hasText: "正在加载会话" });
  await loadingSessions.waitFor();
  sessionsGate.resolve();
  await page.locator("main").getByRole("alert").waitFor();
  assert.equal(await loadingSessions.count(), 0);
  assert.equal(await page.getByText("暂无已登录会话").count(), 0);
  await page.route("**/api/auth/sessions", route => route.fulfill({ json: { sessions: [], current_session_id: "" } }), { times: 1 });
  await page.getByRole("button", { name: "重试", exact: true }).click();
  await page.getByRole("status").filter({ hasText: "暂无已登录会话" }).waitFor();
  await page.getByRole("tab", { name: "账号与更新" }).click();
  await page.getByRole("tab", { name: "会话与安全" }).click();
  assert.ok(await page.evaluate(url => fetch(url).then(() => false, () => true), blobURL));
  await page.getByText("ONEXPLAYER", { exact: true }).waitFor();
  assert.match(await page.locator("body").innerText(), /桌面端 · Windows \(x86_64\) · 刚刚活跃/);
  assert.equal((await page.locator("body").innerText()).split("Edge · macOS").length, 2);
  assert.match(await page.locator("body").innerText(), /移动端 · Android · 2 小时前活跃/);
  await page.getByRole("tab", { name: "账号与更新" }).click();
  await page.getByRole("button", { name: "检查更新", exact: true }).click();
  await page.locator('button[data-tip="检查失败"]').waitFor();
  const sidebar = page.locator("aside");
  await sidebar.getByRole("alert").filter({ hasText: "检查失败" }).waitFor();
  await trigger.click();
  await menu.getByText("English", { exact: true }).click();
  await page.locator('button[data-tip="Check failed"]').waitFor();
  assert.equal(await theme.getByRole("radio").count(), 3);
  await theme.getByRole("radio", { checked: true }).press("End");
  assert.equal(await theme.getByRole("radio", { name: "System" }).getAttribute("aria-checked"), "true");
  const copyServer = sidebar.getByRole("button", { name: /Copy server address/ });
  await page.evaluate(() => {
    document.execCommand = () => false;
    Object.defineProperty(navigator, "clipboard", {
      configurable: true, value: { writeText: async () => { throw new Error("denied"); } },
    });
  });
  await copyServer.click();
  const copyError = sidebar.getByRole("alert").filter({ hasText: "Copy failed" });
  assert.ok(await copyError.evaluate(el => {
    const box = el.getBoundingClientRect();
    const parent = el.parentElement.getBoundingClientRect();
    return el.scrollWidth <= el.clientWidth && box.bottom <= parent.bottom && box.top >= parent.top;
  }), "A multiline copy error fits inside the server address row.");
  const errorColor = await copyError.evaluate(el => getComputedStyle(el).color);
  await page.evaluate(() => { navigator.clipboard.writeText = async () => {}; });
  await copyServer.click();
  const copied = sidebar.getByRole("status").filter({ hasText: "Copied" });
  assert.notEqual(await copied.evaluate(el => getComputedStyle(el).color), errorColor);
  assert.equal(await copyError.count(), 0);
  await page.evaluate(() => { delete navigator.clipboard; });
  const about = page.locator("section").filter({ has: page.locator("#about-xdesk") }).last();
  await about.getByText("Client version", { exact: true }).waitFor();
  await about.getByText("Server version", { exact: true }).waitFor();
  const digestTitle = about.getByText("Server SHA-256", { exact: true });
  assert.equal(await digestTitle.isVisible(), false);
  assert.doesNotMatch(await sidebar.innerText(), /01234567|abababab|sha-?256/i);
  const tips = await sidebar.locator("[data-tip]").evaluateAll(elements => elements.map(el => el.dataset.tip).join(" "));
  assert.ok(tips.includes("Server online · v" + APP_VERSION));
  assert.doesNotMatch(tips, /01234567|abababab|sha-?256/i);
  assert.equal((await sidebar.innerText()).split("v" + APP_VERSION).length - 1, 1, "avoid a duplicate server version");
  const buildDetails = about.getByText("Build details", { exact: true });
  await buildDetails.click();
  await digestTitle.waitFor();
  await about.getByText("SQLite schema version", { exact: true }).waitFor();
  assert.equal(await about.getByText("Desktop build ID", { exact: true }).count(), 0);
  await buildDetails.click();
  await digestTitle.waitFor({ state: "hidden" });
  const releaseHistoryChunk = page.waitForRequest(/\/assets\/ReleaseHistory-.*\.js$/);
  await page.getByText("Release history", { exact: true }).click();
  await releaseHistoryChunk;
  await page.locator(".group\\/history").getByText("Current", { exact: true }).waitFor();
  await page.getByRole("tab", { name: "Sessions and security" }).click();
  await page.getByText("Signed-in sessions").waitFor();
  assert.doesNotMatch(await page.locator("[data-tip]").evaluateAll(els => els.map(el => el.dataset.tip).join(" ")), /\p{Script=Han}/u);
  assert.match(await page.locator("body").innerText(), /Desktop · Windows \(x86_64\) · Active just now/);
  assert.match(await page.locator("body").innerText(), /Mobile · Android · Active 2 h ago/);
  async function submitTwice(url, button, respond) {
    const gate = Promise.withResolvers();
    let calls = 0;
    const handler = async route => {
      if (route.request().method() === "GET") return route.fallback();
      calls++;
      await gate.promise;
      await route.fulfill({ json: respond ? respond() : { ok: true } });
    };
    await page.route(url, handler);
    const matchesMutation = request => request.method() !== "GET" && request.url().endsWith(url.slice(2));
    const requested = page.waitForRequest(matchesMutation);
    await button.evaluate(el => {
      const form = el.type === "submit" ? el.form : null;
      for (let i = 0; i < 2; i++) {
        if (form) form.dispatchEvent(new Event("submit", { bubbles: true, cancelable: true }));
        else el.click();
      }
    });
    await requested;
    assert.ok(await button.isDisabled());
    const response = page.waitForResponse(result => matchesMutation(result.request()));
    gate.resolve();
    await response;
    await page.unroute(url, handler);
    assert.equal(calls, 1);
  }

  await page.getByLabel("Current password", { exact: true }).fill("old-password");
  let passwordPosts = 0;
  page.on("request", request => {
    if (request.method() === "POST" && new URL(request.url()).pathname === "/api/auth/password") passwordPosts++;
  });
  await page.getByLabel(/New password/).fill("界".repeat(25));
  await page.getByRole("button", { name: "Update password" }).click();
  await page.getByRole("alert").filter({ hasText: "Password must be at most 72 bytes (UTF-8)" }).waitFor();
  assert.equal(passwordPosts, 0);
  await page.getByLabel(/New password/).fill("new-password-example");
  await submitTwice("**/api/auth/password", page.getByRole("button", { name: "Update password" }));
  await page.getByRole("status").filter({ hasText: "Password updated" }).waitFor();
  const signOutSession = page.getByRole("button", { name: "Sign out", exact: true }).first();
  await submitTwice("**/api/auth/sessions/3", signOutSession);

  const serverTab = page.getByRole("tab", { name: "Server configuration" });
  const usersURL = "**/api/admin/users";
  const preloadGate = Promise.withResolvers();
  const started = page.waitForRequest(usersURL);
  await page.route(usersURL, async route => {
    await preloadGate.promise;
    await route.abort().catch(() => {});
  }, { times: 1 });
  await serverTab.click();
  const initialUsers = await started;
  const cancelled = page.waitForEvent("requestfailed", request => request === initialUsers);
  await page.getByRole("tab", { name: "Sessions and security" }).click();
  await cancelled;
  preloadGate.resolve();
  await serverTab.click();
  const create = page.getByRole("button", { name: "Create user" });
  await page.getByLabel("New username").fill("remote-user");
  await page.getByLabel("Initial password").fill("initial-password");
  const created = { id: "new", username: "remote-user", is_admin: false };
  await submitTwice(usersURL, create, () => {
    data["/api/admin/users"].users.push(created);
    return { user: created };
  });
  await page.getByRole("status").filter({ hasText: "Account created" }).waitFor();
  const userRow = page.getByText("remote-user", { exact: true }).locator("../..");
  await userRow.getByRole("button", { name: "Reset password" }).click();
  await userRow.getByPlaceholder("New password (15+ characters)").fill("reset-password-example");
  await submitTwice("**/api/admin/users/new/password", userRow.getByRole("button", { name: "Confirm" }));
  await page.getByRole("status").filter({ hasText: "Password reset" }).waitFor();
  await userRow.getByRole("button", { name: "Delete" }).click();
  await submitTwice("**/api/admin/users/new", userRow.getByRole("button", { name: "Confirm deletion" }), () => {
    data["/api/admin/users"].users.pop();
    return { ok: true };
  });
  await userRow.waitFor({ state: "detached" });
  await page.getByRole("tab", { name: "Sessions and security" }).click();
  const search = page.getByRole("button", { name: "Commands or jump…", exact: true });
  const tip = page.getByRole("tooltip");
  await search.hover();
  await page.waitForTimeout(320);
  assert.equal(await tip.count(), 0, "Wide search already shows the shortcut");
  await page.setViewportSize({ width: 768, height: 720 });
  await search.hover();
  await tip.waitFor();
  assert.equal(await tip.locator("kbd").innerText(), await search.getAttribute("data-tip-kbd"));
  await search.click();
  const closeSearch = page.locator('button[data-tip-kbd="Esc"]');
  await closeSearch.hover();
  const dialogTip = page.locator('[role="tooltip"]').filter({ hasText: "Close" });
  await dialogTip.waitFor();
  assert.equal(await dialogTip.locator("span").innerText(), "Close");
  assert.ok(await dialogTip.evaluate(el => {
    const rect = el.getBoundingClientRect();
    el.style.pointerEvents = "auto";
    const top = document.elementFromPoint(rect.x + rect.width / 2, rect.y + rect.height / 2);
    el.style.pointerEvents = "none";
    return el.contains(top);
  }), "Search dialog obscures close tooltip");
  const query = page.locator(".animate-modal-enter input");
  await query.fill("macOS");
  await page.locator("[data-palette-selected=true] .lucide-laptop").waitFor();
  await closeSearch.click();
  await closeSearch.waitFor({ state: "detached" });
  await search.click();
  assert.equal(await query.inputValue(), "");
  await query.press("Escape");
  for (const width of [320, 375, 768, 900, 1240]) {
    await page.setViewportSize({ width, height: 720 });
    await trigger.click();
    const box = await menu.boundingBox();
    assert.ok(box.x >= 0 && box.x + box.width <= width, JSON.stringify({ width, box }));
    assert.equal(await page.evaluate(() => document.documentElement.scrollWidth), width);
    await page.keyboard.press("Escape");
    assert.equal(await menu.count(), 0);
  }
  await trigger.click();
  await page.locator("h1").click();
  assert.equal(await menu.count(), 0);
  await page.locator("nav").getByText("Streaming & input", { exact: true }).click();
  await page.locator("summary").filter({hasText: "Advanced video settings"}).click();
  const limit = page.getByRole("combobox", { name: "Video bitrate limit" });
  await limit.click();
  await page.getByRole("option", { name: "1.5 Mbps", exact: true }).click();
  await page.getByText(/675 MB per hour/).waitFor();
  const caps = page.getByRole("radiogroup", { name: "Frame rate limit" });
  await caps.getByRole("radio", { checked: true }).press("End");
  assert.equal(await caps.getByRole("radio", { checked: true }).innerText(), "144");
  await caps.getByRole("radio", { checked: true }).press("Home");
  assert.equal(await caps.getByRole("radio", { checked: true }).innerText(), "30");
  assert.equal(await caps.locator('[tabindex="0"]').count(), 1);
  await page.locator("nav").getByText("My devices", { exact: true }).click();
  await checkDeviceActions("File manager", "Remote terminal");
  assert.ok(await page.locator("article [data-tip*=macOS]").first().count());
  await page.getByRole("button", { name: "ALL", exact: true }).click();
  const online = page.getByRole("button",{name:"Online only"});
  await online.click();
  assert.equal(await online.getAttribute("aria-pressed"),"true");
  await online.click();
  const actions = page.getByRole("button", { name: "Device actions", exact: true });
  const details = page.getByRole("dialog", { name: "Device details" });
  await page.getByRole("button", { name: "Device details · Office" }).click();
  await details.getByText("work", { exact: true }).waitFor();
  await details.getByText("macOS", { exact: true }).waitFor();
  await details.getByText("1920x1080", { exact: true }).waitFor();
  await page.keyboard.press("Escape");
  await details.waitFor({ state: "detached" });
  await actions.click();
  await menu.getByRole("menuitem", { name: "Device details", exact: true }).click();
  await details.getByRole("button", { name: "Close" }).click();
  await details.waitFor({ state: "detached" });
  for (const name of ["Device actions", "Connection mode"]) {
    const button = page.getByRole("button", { name, exact: true });
    for (const key of ["Tab", "Shift+Tab"]) {
      await button.click();
      await menu.getByRole("menuitem").first().waitFor();
      assert.ok(await menu.evaluate(el => el.contains(document.activeElement)));
      await page.keyboard.press(key);
      await menu.waitFor({ state: "detached" });
      assert.ok(await button.evaluate(el => document.activeElement !== el && document.activeElement instanceof HTMLButtonElement));
    }
  }
  await page.setViewportSize({ width: 640, height: 220 });
  await actions.click();
  const emptyTask = page.waitForResponse(response => new URL(response.url()).pathname === "/api/devices/work/update-task");
  await menu.getByRole("menuitem", { name: "Update channel" }).click();
  assert.deepEqual(await (await emptyTask).json(), {});
  const dialog = page.getByRole("dialog", { name: "Update channel" });
  await dialog.waitFor();
  // An empty response from the task endpoint must leave the channel dialog usable.
  assert.equal(await dialog.getByText("vundefined", { exact: false }).count(), 0);
  const dialogBox = await dialog.boundingBox();
  assert.ok(dialogBox.y >= 0 && dialogBox.y + dialogBox.height <= 220);
  const dialogBody = dialog.locator(".overflow-y-auto");
  assert.ok(await dialogBody.evaluate(el => el.scrollHeight > el.clientHeight));
  assert.ok(await dialog.getByRole("button", { name: "Cancel", exact: true }).evaluate(el => {
    const rect = el.getBoundingClientRect();
    return el.contains(document.elementFromPoint(rect.x + rect.width / 2, rect.y + rect.height / 2));
  }));
  await dialog.getByRole("button", { name: "Cancel", exact: true }).click();
  await dialog.waitFor({ state: "detached" });
  await page.setViewportSize({ width: 1240, height: 720 });
  await actions.click();
  await menu.getByRole("menuitem", { name: "Remote update", exact: true }).click();
  await page.getByRole("button", { name: "Remote update", exact: true }).click();
  await page.getByText(/Scheduled v1\.2\.3/).waitFor();
  const editMeta = async () => {
    await actions.click();
    await page.getByText("Group & notes", { exact: true }).click();
    const group = page.locator("article input").first();
    assert.ok(await group.evaluate(el => el === document.activeElement));
    return group;
  };
  const group = await editMeta();
  await group.fill("Discard");
  await group.press("Escape");
  assert.equal(await (await editMeta()).inputValue(), "ALL");
  await group.fill("Studio");
  await page.locator("article input").last().press("Enter");
  await page.getByRole("button", { name: "Studio", exact: true }).waitFor();
  await page.locator("article").waitFor();
  await page.route("**/api/audit-logs", failRead, { times: 1 });
  await page.locator("nav").getByText("Audit log", { exact: true }).click();
  const auditError = page.getByRole("alert").filter({ hasText: "Could not load log" });
  await auditError.waitFor();
  assert.equal(await page.getByText("No matching events").count(), 0);
  await page.getByRole("button", { name: "Refresh", exact: true }).click();
  await page.locator(".audit-row summary").click();
  assert.equal(await auditError.count(), 0);
  assert.equal((await page.locator(".audit-row details").innerText()).split("Audit test detail").length, 2);
  assert.equal((await page.getByLabel("Filter by device").boundingBox()).height, 32);
  assert.ok((await page.getByRole("button", { name: "Load more" }).boundingBox()).width < 200);
  const auditQuery = page.getByPlaceholder("Search devices, IPs or details…");
  await auditQuery.fill("lab-42");
  await page.getByText(/No matches yet. Loaded 1/).waitFor();
  await page.getByRole("button", { name: "Load more" }).click();
  await page.getByText("Loaded 2", { exact: true }).waitFor();
  await page.getByText("Matched 1", { exact: true }).waitFor();
  await page.getByLabel("Filter by device").click();
  await page.getByRole("option", { name: "Office · lab-42" }).click();
  await auditQuery.fill("target_host");
  await page.locator(".audit-row summary").click();
  await page.locator(".audit-row details p").getByText("[2001:db8::1]:1234").waitFor();
  const download = page.waitForEvent("download");
  await page.getByRole("button", { name: "Export CSV" }).click();
  const csv = await readFile(await (await download).path(), "utf8");
  assert.ok(csv.includes('"\' =1+2"') && csv.includes("[2001:db8::1]:1234"));
  assert.ok(!csv.includes("Audit test detail") && !csv.includes("target_host"));

  const phone = {
    id: "phone", name: "Android phone", os: "Android 15", version: APP_VERSION,
    codecs: "", controller_online: true, online: false, allow_remote_control: true,
  };
  const desktop = data["/api/devices"].devices[0];
  desktop.online = false;
  data["/api/devices"].devices.push(phone);
  await page.reload();
  const mobileSection = page.getByRole("region", { name: "Mobile devices" });
  const phoneStatus = mobileSection.getByRole("status");
  const watch = mobileSection.getByRole("button", { name: "Watch screen", exact: true });
  await mobileSection.getByText("Online", { exact: true }).waitFor();
  assert.equal(await phoneStatus.innerText(), "Online");
  assert.equal(await mobileSection.getByText("Mobile · Client only", { exact: true }).count(), 1);
  assert.equal(await page.locator('[data-tip="1 online of 2"]').innerText(), "1/2");
  await page.getByText("Devices: 2 · Online: 1", { exact: true }).waitFor();
  assert.equal(await watch.count(), 0);
  await page.getByRole("button", { name: "Online only" }).click();
  await mobileSection.getByText("Android phone", { exact: true }).waitFor();
  phone.online = true;
  await page.reload();
  await watch.waitFor();
  assert.equal(await phoneStatus.innerText(), "Sharing");
  await page.evaluate(() => {
    window.open = url => { document.body.dataset.stream = url; return window; };
  });
  for (const method of ["keyboard", "click"]) {
    await search.click();
    await query.fill("Android phone");
    const phoneRow = page.getByRole("dialog").getByRole("option", { name: /Android phone.*Watch screen/ });
    await phoneRow.waitFor();
    assert.equal(await page.getByRole("dialog").getByText("Files", { exact: true }).count(), 0);
    if (method === "keyboard") await query.press("Enter");
    else await phoneRow.click();
    await page.waitForFunction(() => !!document.body.dataset.stream);
    assert.equal(await page.getByRole("dialog").count(), 0);
    const url = new URL(await page.locator("body").getAttribute("data-stream"));
    assert.ok(!url.href.includes("xdp1_"));
    assert.equal(await page.evaluate(() => JSON.stringify([localStorage,sessionStorage]).includes("xdp1_")),false);
    assert.equal(url.searchParams.get("stream"), "phone");
    assert.equal(url.searchParams.get("view"), "1");
    await page.evaluate(() => delete document.body.dataset.stream);
    await closeSearch.waitFor({ state: "detached" });
  }
  phone.online = false;
  phone.controller_online = false;
  await page.reload();
  await mobileSection.getByText("Offline", { exact: true }).waitFor();
  assert.equal(await watch.count(), 0);
  desktop.online = true;

  await page.getByRole("button", { name: "Usage guide" }).click();
  const resetRequest = page.waitForRequest(request => new URL(request.url()).pathname === "/api/account/preferences" &&
    request.method() === "PATCH" && request.postDataJSON().stream_hint_seen === false);
  await page.getByRole("button", { name: "Reset the first-stream hint" }).click();
  await resetRequest;
  await page.getByText("The hint will appear on your next stream.").waitFor();
  assert.equal(data["/api/account/sync"].preferences.stream_hint_seen, false);

  // Check the production import graph, including routes opened directly in new windows.
  for (const tool of ["files", "workspace", "terminal", "stream"]) {
    await page.goto(`http://localhost/?${tool}=work`);
    const selector = tool === "stream" ? "video, canvas" : tool === "terminal" ? "main section [data-tip-truncate]" : "header + main";
    await page.locator(selector).first().waitFor({ state: "attached" });
  }
  // The port-forwarding tool opens only in a native window. Control each IPC
  // read to cover the first load and a failed refresh without timing the poll.
  await page.addInitScript(() => {
    localStorage.setItem("xdesk_custom_server_url", location.origin);
    window.__XDESK_TOOL_DEVICE_ID__ = "work";
    window.__XDESK_TOOL_MODE__ = "port_forward";
    window.__TAURI_INTERNALS__ = { invoke: async (cmd, args) => {
      if (cmd !== "port_forward_request" || args.command.action !== "status") return null;
      const read = Promise.withResolvers();
      window.forwardRead = read;
      return read.promise.finally(() => { window.forwardRead = undefined; });
    } };
  });
  await page.goto("http://localhost/");
  const emptyMappings = page.getByText(/Map a local port to/);
  await page.getByRole("status").filter({ hasText: "Loading port mappings" }).waitFor();
  assert.equal(await emptyMappings.count(), 0);
  await page.waitForFunction(() => !!window.forwardRead);
  await page.evaluate(() => window.forwardRead.resolve([{
    id: "mapping", device_id: "work", name: "Demo mapping", protocol: "tcp",
    local_port: 8000, target_port: 80, target_host: "", listening: false, active_connections: 0,
  }]));
  const mapping = page.getByRole("heading", { name: "Demo mapping" });
  await mapping.waitFor();
  await page.evaluate(() => window.dispatchEvent(new Event("focus")));
  await page.waitForFunction(() => !!window.forwardRead);
  await page.evaluate(() => window.forwardRead.reject(new Error("port_forward_helper_missing")));
  await page.getByRole("alert").filter({ hasText: "unavailable" }).waitFor();
  assert.ok(await mapping.isVisible());
  await page.getByRole("button", { name: "Retry", exact: true }).click();
  await page.waitForFunction(() => !!window.forwardRead);
  await page.evaluate(() => window.forwardRead.resolve([]));
  await emptyMappings.waitFor();
  assert.equal(await mapping.count(), 0);
  console.log("Device actions, grouping, palette, audit log, languages, sessions and lazy routes passed.");
} finally {
  await browser.close();
}
