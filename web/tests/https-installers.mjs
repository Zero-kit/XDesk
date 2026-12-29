// Exercise a real isolated Go service, production SPA, and a second browser
// context. Set XDESK_TEST_DMG to test a built macOS installer instead of bytes.
import assert from "node:assert/strict";
import { createHash, randomUUID } from "node:crypto";
import { execFileSync, spawn } from "node:child_process";
import { once } from "node:events";
import { mkdir, mkdtemp, readFile, rm, writeFile } from "node:fs/promises";
import { tmpdir } from "node:os";
import { basename, join } from "node:path";
import { setTimeout as delay } from "node:timers/promises";
import { chromium } from "playwright";
import { APP_VERSION } from "../src/lib/product.ts";

const tmp = await mkdtemp(join(tmpdir(), "xdesk-install-test-"));
const pkg = process.env.XDESK_TEST_DMG;
const name = "XDesk_" + APP_VERSION + "_aarch64.dmg";
const bytes = pkg ? await readFile(pkg) : Buffer.from("installer transport fixture");
const hash = data => createHash("sha256").update(data).digest("hex");
const versionDir = join(tmp, "packages", APP_VERSION);
const setup = randomUUID();
const binary = join(tmp, "xdesk-server");
let server, browser;
try {
  if (pkg) assert.equal(basename(pkg), name);
  await mkdir(versionDir, { recursive: true });
  await writeFile(join(versionDir, name), bytes);
  await writeFile(join(versionDir, "SHA256SUMS"), hash(bytes) + "  " + name + "\n");
  execFileSync("go", ["build", "-o", binary, "./cmd/xdesk-server"], { cwd: "../server" });
  const env = {
    PATH: process.env.PATH, HOME: tmp, XDESK_ADDR: "127.0.0.1:0", XDESK_SETUP_TOKEN: setup,
    XDESK_DB_PATH: join(tmp, "test.db"), XDESK_DISABLE_TURN: "true", XDESK_INSTALLERS_DIR: join(tmp, "packages"),
  };
  server = spawn(binary, [], { cwd: tmp, env, stdio: ["ignore", "ignore", "pipe"] });
  let port;
  server.stderr.on("data", d => { port ||= /listening on 127\.0\.0\.1:(\d+) /.exec(String(d))?.[1]; });
  for (let i = 0; !port && i < 200 && server.exitCode === null; i++) await delay(50);
  assert.ok(port, "local test server failed to start");
  const origin = "https://desk.test:" + port;
  browser = await chromium.launch({ args: ["--host-resolver-rules=MAP desk.test 127.0.0.1", "--no-proxy-server"] });
  const owner = await browser.newPage({ locale: "en-US", ignoreHTTPSErrors: true });
  owner.setDefaultTimeout(12000);
  await owner.goto(origin);
  await owner.getByRole("button", {name:"Set up first administrator"}).click();
  await owner.getByLabel("Setup token").fill(setup);
  await owner.locator("input[autocomplete=username]").fill("owner");
  await owner.locator("input[autocomplete=new-password]").fill(randomUUID());
  await owner.getByRole("button", {name:"Create admin and continue"}).click();
  await owner.getByRole("button", {name:"Finish setup and continue"}).click();
  await owner.getByRole("button", {name:"Install XDesk on another computer"}).click();
  const dialog = owner.getByRole("dialog");
  await dialog.getByRole("img", {name:"Installation QR code"}).waitFor();
  const link = await dialog.locator("code").first().textContent();
  assert.equal(link, origin + "/#install");
  const receiver = await browser.newPage({
    locale: "zh-CN", ignoreHTTPSErrors: true, viewport: { width: 900, height: 880 },
    userAgent: "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7)", reducedMotion: "reduce",
  });
  receiver.setDefaultTimeout(12000);
  const requested = [];
  receiver.on("request", request => requested.push(request.url()));
  await receiver.goto(link);
  const download = receiver.getByRole("button", { name: /下载 macOS 版/ });
  await download.waitFor();
  if (process.env.XDESK_INSTALL_SHOT) {
    await receiver.screenshot({path:process.env.XDESK_INSTALL_SHOT, fullPage:true, animations:"disabled"});
  }
  const [file] = await Promise.all([receiver.waitForEvent("download"), download.click()]);
  assert.equal(file.suggestedFilename(),name);
  const received = await readFile(await file.path());
  assert.equal(hash(received), hash(bytes));
  assert.ok(requested.every(url => url.startsWith(origin + "/") && !url.includes("/api/auth/")));
  console.log(pkg ? "Real DMG" : "Synthetic fixture",name, received.length,"bytes SHA-256",hash(received));
  console.log("Local HTTPS administrator setup, QR availability check, separate signed-out browser, download and digest passed.");
  await rm(join(versionDir, name));
  await receiver.reload();
  await receiver.getByRole("alert").filter({hasText:"暂时没有可下载"}).waitFor();
  assert.equal(await download.count(),0);
  const removed = await receiver.evaluate(async path => (await fetch(path, { credentials: "omit" })).status,
    "/api/installers/" + APP_VERSION + "/" + name);
  assert.equal(removed, 404);
  console.log("Removed file hidden from installation page. Previous URL returns 404.");
} finally {
  await browser?.close();
  if (server && server.exitCode === null) { server.kill(); await once(server, "exit"); }
  await rm(tmp, { recursive:true, force:true });
}
