// Optional browser regression against the production build with local fixtures only.
import { APP_VERSION, GITHUB_REPO } from "../src/lib/product.ts";
import assert from "node:assert/strict";
import { createRequire } from "node:module";
import { join } from "node:path";

const { chromium } = createRequire(import.meta.url)("playwright");
const browser = await chromium.launch({ executablePath: process.env.CHROMIUM_PATH });
try {
  const page = await browser.newPage({ reducedMotion: "reduce", locale: "en-US" });
  page.setDefaultTimeout(4000);
  const now = Math.floor(Date.now() / 1000);
  const data = {
    "/api/auth/ws-ticket": { ticket: "local-fixture" },
    "/api/health": { status: "ok", initialized: true, registration_open: true, version: APP_VERSION },
    "/api/account/sync": { sync_rev: 0, preferences: { onboarding_completed: true, language: "zh", stream_hint_seen: true }, device_preferences: [] },
    "/api/auth/me": { user: { id: "1", username: "demo" } },
    "/api/devices": { devices: [
      { id: "work", name: "Office", os: "darwin", group_name: "ALL", online: true, privacy_active: false, allow_remote_control: true, codecs: "h264", resolution: "1920x1080", version: APP_VERSION },
    ] },
    "/api/account/update-channel": { account_update_channel: "stable", devices: [
      { device_id: "work", update_channel: "", update_channel_locked: false, update_channel_rev: 0, effective_update_channel: "stable", reported_update_channel_rev: null },
    ] },
    "/api/audit-logs": { more: true, logs: [
      { id: "test", created_at: now, action: "sample", detail: "Audit test detail", device_name: "Office", device_id: "work" },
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
    if (pathname === "/api/devices") deviceReads++;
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
  await page.getByRole("button", { name: "Dark", exact: true }).click();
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
  await page.locator("nav").getByText("账号与安全").click();
  await page.getByRole("tab", { name: "会话与安全" }).click();
  assert.ok(await page.evaluate(url => fetch(url).then(() => false, () => true), blobURL));
  await page.getByText("ONEXPLAYER", { exact: true }).waitFor();
  assert.match(await page.locator("body").innerText(), /桌面端 · Windows \(x86_64\) · 刚刚活跃/);
  assert.equal((await page.locator("body").innerText()).split("Edge · macOS").length, 2);
  assert.match(await page.locator("body").innerText(), /移动端 · Android · 2 小时前活跃/);
  await page.getByRole("tab", { name: "账号与更新" }).click();
  await page.getByRole("button", { name: "检查更新", exact: true }).click();
  await page.locator('button[data-tip="检查失败"]').waitFor();
  await trigger.click();
  await menu.getByText("English", { exact: true }).click();
  await page.locator('button[data-tip="Check failed"]').waitFor();
  await page.getByRole("tab", { name: "Sessions and security" }).click();
  await page.getByText("Signed-in sessions").waitFor();
  assert.doesNotMatch(await page.locator("[data-tip]").evaluateAll(els => els.map(el => el.dataset.tip).join(" ")), /\p{Script=Han}/u);
  assert.match(await page.locator("body").innerText(), /Desktop · Windows \(x86_64\) · Active just now/);
  assert.match(await page.locator("body").innerText(), /Mobile · Android · Active 2 h ago/);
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
  assert.ok(await dialog.evaluate(el => el.scrollHeight > el.clientHeight));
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
  await page.locator("nav").getByText("Audit log", { exact: true }).click();
  await page.locator(".audit-row summary").click();
  assert.equal((await page.locator(".audit-row details").innerText()).split("Audit test detail").length, 2);
  assert.equal((await page.getByLabel("Filter by device").boundingBox()).height, 32);
  assert.ok((await page.getByRole("button", { name: "Load more" }).boundingBox()).width < 200);
  await page.getByPlaceholder("Search devices, IPs or details…").fill("no-such-event");
  await page.getByText(/No matches in the 1 loaded records/).waitFor();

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
    const url = new URL(await page.locator("body").getAttribute("data-stream"));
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
  console.log("Device actions, grouping, palette, audit log, languages, sessions and lazy routes passed.");
} finally {
  await browser.close();
}
