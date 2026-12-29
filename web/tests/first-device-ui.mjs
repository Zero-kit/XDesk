// Run against the production bundle. No live server or external service is used.
import { installerInventory } from "./installer-fixture.mjs";
import assert from "node:assert/strict";
import { join } from "node:path";
import { launchBrowser } from "./ui-fixture.mjs";
import { APP_VERSION } from "../src/lib/product.ts";

const dist = process.env.XDESK_TEST_WEB_DIST ?? "../server/internal/webui/dist";
const browser = await launchBrowser();
const server = "https://desk.test:8443";
const errors = [], leaks = [];
const screenshot = async (page, name) => {
  if (process.env.XDESK_FIRST_SCREENSHOTS) {
    await page.screenshot({ path: join(process.env.XDESK_FIRST_SCREENSHOTS, name + ".png"), animations: "disabled" });
  }
};

async function fixture(origin, options = {}) {
  const page = await browser.newPage({ locale: "en-US", viewport: { width: 1120, height: 800 }, reducedMotion: "reduce", ...options });
  page.setDefaultTimeout(4500);
  page.on("pageerror", err => errors.push(err.message));
  const requests = [];
  const inventory = { devices: [] };
  const api = {
    "/api/health": { status: "ok", registration_open: false, version: APP_VERSION },
    "/api/auth/me": { user: { id: "1", username: "demo", is_admin: true } },
    "/api/auth/sessions": { sessions: [] },
    "/api/installers": installerInventory(APP_VERSION),
    "/api/devices": inventory,
    "/api/account/sync": { sync_rev: 1, preferences: { onboarding_completed: true, language: "auto" }, device_preferences: [] },
    "/api/account/update-channel": { account_update_channel: "stable", devices: [] },
  };
  await page.addInitScript(() => {
    localStorage.setItem("xdesk_auth_token", "local-fixture");
    Object.defineProperty(navigator, "clipboard", { value: { writeText: async value => { window.lastCopy = value; } } });
    window.open = (...args) => { window.destination = args; };
  });
  await page.route("**/*", async route => {
    const req = route.request();
    const url = new URL(req.url());
    if (url.origin !== origin) {
      leaks.push(url.origin);
      return route.abort();
    }
    if (url.pathname.startsWith("/api/")) {
      requests.push({ path: url.pathname, headers: await req.allHeaders() });
      return route.fulfill({ json: api[url.pathname] ?? {} });
    }
    return route.fulfill({ path: join(dist, url.pathname === "/" ? "index.html" : url.pathname),
      headers: { "Content-Security-Policy": "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; connect-src 'self'" } });
  });
  return { page, requests, api };
}

try {
  const { page } = await fixture(server, { locale: "zh-CN" });
  await page.goto(server + "/?example=not-for-sharing");
  await page.getByText("欢迎使用 XDesk").waitFor();
  assert.doesNotMatch(await page.locator("body").innerText(), /源码|服务端版本|账号与安全|审计日志|临时远程协助|串流与输入|快速跳转|v\d\.\d/);
  assert.equal(await page.locator("main ol > li:visible").count(), 3);
  await screenshot(page, "first-device");
  await page.getByRole("button", { name: "在另一台电脑上安装 XDesk" }).click();
  await page.getByRole("img", { name: "安装链接二维码" }).waitFor();
  await screenshot(page, "first-device-share");
  await page.getByRole("button", { name: "复制安装链接" }).click();
  const shared = await page.evaluate(() => window.lastCopy);
  assert.equal(shared, server + "/#install");
  await page.setViewportSize({ width: 320, height: 610 });
  assert.ok(await page.getByRole("dialog").evaluate(el => el.scrollWidth <= el.clientWidth));
  await page.keyboard.press("Escape");
  assert.ok(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth));
  await screenshot(page, "first-device-mobile");
  await page.getByRole("button", { name: "全部功能" }).click();
  await page.getByText("临时远程协助", { exact: true }).waitFor();
  await page.getByRole("button", { name: "账号与安全", exact: true }).click();
  await page.getByRole("button", { name: "退出当前账号", exact: true }).waitFor();
  await page.close();

  const missing = await fixture(server, { userAgent: "Mozilla/5.0 (Windows NT 10.0)" });
  missing.api["/api/installers"].installers = [];
  await missing.page.goto(server);
  await missing.page.getByRole("button", {name:"Install XDesk on another computer"}).click();
  const unavailable = missing.page.getByRole("dialog");
  await unavailable.getByText(/No desktop installer/).waitFor();
  const noShare = async () => {
    assert.equal(await unavailable.getByRole("img", {name:"Installation QR code"}).count(), 0);
    assert.equal(await unavailable.getByText("Copy installation link").count(), 0);
  };
  await noShare();
  await screenshot(missing.page, "first-device-unavailable");
  for (const malformed of [installerInventory("0.5.0"), {}, {
    ...installerInventory(APP_VERSION), installers: [{ ...installerInventory(APP_VERSION).installers[0], name: "../file.exe" }],
  }]) {
    missing.api["/api/installers"] = malformed;
    await unavailable.getByRole("button", {name:"Retry"}).click();
    await unavailable.getByText(/Could not find a matching download/).waitFor();
    await noShare();
  }
  missing.api["/api/installers"] = installerInventory(APP_VERSION);
  missing.api["/api/installers"].installers = [missing.api["/api/installers"].installers[1]];
  await unavailable.getByRole("button", {name:"Retry"}).click();
  await unavailable.getByText("From this server · macOS ARM64").waitFor();
  await unavailable.getByRole("img", {name:"Installation QR code"}).waitFor();
  await missing.page.goto(server + "/#install");
  await missing.page.getByText(/No installer for/).waitFor();
  assert.equal(await missing.page.getByRole("button", {name:/Download for /}).count(), 0);
  await missing.page.close();

  const local = await fixture("http://localhost");
  await local.page.goto("http://localhost/");
  await local.page.getByRole("button", { name: "Install XDesk on another computer" }).click();
  const address = local.page.getByRole("dialog").getByRole("textbox");
  const qr = local.page.getByRole("img", { name: "Installation QR code" });
  for (const invalid of ["", "https://127.0.0.1:8443", "http://desk.test", "https://user:secret@desk.test", "https://desk.test/?token=x", "https://desk.test/secret"]) {
    await address.fill(invalid);
    assert.equal(await qr.count(), 0);
  }
  await address.fill("desk.test:8443");
  await qr.waitFor();
  await local.page.getByRole("button", { name: "Copy installation link" }).click();
  assert.equal(await local.page.evaluate(() => window.lastCopy), shared);
  // The first device should appear when the controller returns, even with the dialog open.
  local.api["/api/devices"].devices.push({ id: "home", name: "Home computer", online: true, os: "windows",
    allow_remote_control: true, version: APP_VERSION, resolution: "1920x1080" });
  await local.page.evaluate(() => window.dispatchEvent(new Event("focus")));
  await local.page.getByText("Home computer", { exact: true }).first().waitFor();
  assert.equal(await local.page.getByRole("dialog").count(), 0);
  await local.page.getByRole("button", { name: "Connect", exact: true }).first().waitFor();
  await local.page.close();

  for (const [name, ua] of [["Windows", "Windows NT 10.0"], ["macOS", "Macintosh"], ["Linux", "X11; Linux"]]) {
    // A link opened later follows the live server version, even in an existing session.
    const target = await fixture(server, { userAgent: "Mozilla/5.0 (" + ua + ")" });
    const { page, api, requests } = target;
    await page.context().addCookies([{ name: "fixture", value: "private", url: server }]);
    api["/api/installers"] = installerInventory("0.9.9-dev.7");
    await page.goto(shared);
    await page.getByRole("button", { name: "Download for " + name }).click();
    assert.deepEqual(await page.evaluate(() => window.destination), [
      server + "/api/installers/0.9.9-dev.7/" + api["/api/installers"].installers.find(a => a.os === name).name, "_blank", "noopener,noreferrer",
    ]);
    await page.getByRole("button", { name: "Copy server address" }).click();
    assert.equal(await page.evaluate(() => window.lastCopy), server);
    assert.ok(requests.length > 0 && requests.every(({ path, headers }) =>
      path === "/api/installers" && !headers.cookie && !headers.authorization && !headers["x-xdesk-session"]));
    await page.close();
  }
  const phone = await fixture(server, { userAgent: "Mozilla/5.0 (Linux; Android 14)", viewport: { width: 360, height: 700 } });
  phone.api["/api/installers"].version = "";
  await phone.page.goto(shared);
  await phone.page.getByRole("alert").waitFor();
  assert.equal(await phone.page.getByRole("button", { name: /^Download/ }).count(), 0);
  phone.api["/api/installers"].version = APP_VERSION;
  await phone.page.getByRole("button", { name: "Retry" }).click();
  await phone.page.getByRole("button", { name: "Windows" }).waitFor();
  await phone.page.getByRole("button", { name: "Copy installation link" }).click();
  assert.equal(await phone.page.evaluate(() => window.lastCopy), shared);
  assert.equal(await phone.page.getByRole("button", { name: "Download for Linux" }).count(), 0);
  assert.ok(await phone.page.evaluate(() => document.documentElement.scrollWidth <= innerWidth));
  await phone.page.close();
  assert.deepEqual(errors, []);
  assert.deepEqual(leaks, []);
  console.log("First computer setup, HTTPS-only QR sharing, anonymous install links, OS selection and live version matching passed.");
} finally {
  await browser.close();
}
