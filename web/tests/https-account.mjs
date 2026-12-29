// Run from web/ after npm run build. Only the isolated loopback fixture is used.
import assert from "node:assert/strict";
import { execFileSync, spawn } from "node:child_process";
import { createHmac, randomUUID } from "node:crypto";
import { once } from "node:events";
import { mkdtemp, rm } from "node:fs/promises";
import { createServer } from "node:net";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { setTimeout as delay } from "node:timers/promises";
import { chromium } from "playwright";

function authenticator(secret) {
  const bits = [...secret].map(c => {
    const index = "ABCDEFGHIJKLMNOPQRSTUVWXYZ234567".indexOf(c);
    assert.ok(index >= 0);
    return index.toString(2).padStart(5, "0");
  }).join("");
  const key = Buffer.from(bits.match(/.{8}/g).map(x => parseInt(x, 2)));
  const counter = Buffer.alloc(8);
  counter.writeBigUInt64BE(BigInt(Math.floor(Date.now() / 30000)));
  const digest = createHmac("sha1", key).update(counter).digest();
  return String((digest.readUInt32BE(digest[19] & 15) & 0x7fffffff) % 1000000).padStart(6, "0");
}

const setupToken = randomUUID();

async function exercise(page, url) {
  page.setDefaultTimeout(15000);
  const violations = [];
  page.on("console", msg => {
    if (msg.text().startsWith("blocked-directive")) violations.push(msg.text());
  });
  await page.addInitScript(() => {
    document.addEventListener("securitypolicyviolation", e => console.log("blocked-directive", e.violatedDirective));
  });
  const response = await page.goto(url);
  assert.match(response.headers()["content-security-policy"], /script-src 'self';/);
  assert.match(response.headers()["content-security-policy"], /connect-src 'self';/);
  const username = page.locator("input[autocomplete=username]");
  const password = page.locator("input[autocomplete=new-password], input[autocomplete=current-password]");
  const value = "😀".repeat(15);
  const otp = page.locator("[autocomplete=one-time-code]");
  const click = name => page.getByRole("button", { name }).first().click();
  const tab = name => page.getByRole("tab", { name }).click();
  async function manage() {
    await page.locator("nav").getByRole("button", { name: /Account & security|账号与安全/ }).click();
    await tab(/会话与安全|Sessions and security/);
    await click(/管理双因素认证|Manage two-factor/);
    await page.locator("input[autocomplete=current-password]").fill(value);
  }
  await click(/初始化管理员|Set up first administrator/);
  await page.getByLabel(/初始化令牌|Setup token/).fill(setupToken);
  await page.locator("input[autocomplete=new-password]").waitFor();
  await username.fill("localfixture");
  await page.evaluate(async () => {
    const audio = new AudioContext();
    for (const path of ["/mic-capture.js", "/relay-audio.js"]) await audio.audioWorklet.addModule(path);
    await audio.close();
  });
  await password.fill(value);
  await password.press("Enter");
  await page.waitForFunction(() => localStorage.getItem("xdesk_auth_token")?.startsWith("session:"));
  // Resume the authenticated session without modifying the setup wizard’s network settings.
  await page.reload();
  // Real HTTPS origin, cookie session, Go CSP and SPA. Stub only the
  // upstream catalog result and keep this check independent of the Internet.
  let catalogSeen = false;
  await page.route(url + "/api/releases/stable", route => {
    const headers = route.request().headers();
    assert.ok(headers["x-xdesk-session"] && !headers.authorization);
    catalogSeen = true;
    return route.fulfill({ json: { schema: 1, releases: [{ tag_name: "v99.0.0", notes: "Fixture server update" }] } });
  });
  await page.locator("nav").getByRole("button", { name: "Account & security", exact: true }).click();
  await tab("Server configuration");
  const upgrade = page.locator("details").filter({hasText:"Server upgrade"});
  await upgrade.locator("summary").click();
  await upgrade.getByRole("button", { name: "Check for server updates" }).click();
  await upgrade.getByText("Fixture server update").waitFor();
  await upgrade.getByText(/Checked 0 hosts/).waitFor();
  assert.ok(catalogSeen);
  await manage();
  await click(/获取设置密钥|Get setup key/);
  const secret = await page.locator("form code").innerText();
  await otp.fill(authenticator(secret));
  await click(/启用双因素认证|Enable two-factor/);
  const codes = (await page.locator("section pre").innerText()).trim().split("\n");
  assert.equal(new Set(codes).size, 8);
  await tab(/账号与更新|Account and updates/);
  await click(/退出当前账号|Sign out/);
  await username.fill("localfixture");
  await password.fill(value);
  await password.press("Enter");
  await otp.fill(codes[0]);
  await otp.press("Enter");
  await manage();
  await otp.fill(codes[1]);
  await click(/关闭双因素认证|Disable two-factor/);
  await page.locator("section [role=status]").filter({ hasText: /is off|已关闭/ }).waitFor();
  assert.deepEqual(violations, []);
}

const dir = await mkdtemp(join(tmpdir(), "xdesk-account-"));
let browser, server;
try {
  const binary = join(dir, "xdesk-server");
  execFileSync("go", ["build", "-o", binary, "./cmd/xdesk-server"], { cwd: "../server" });
  const probe = createServer();
  probe.listen(0, "127.0.0.1");
  await once(probe, "listening");
  const addr = "127.0.0.1:" + probe.address().port;
  await new Promise(resolve => probe.close(resolve));
  server = spawn(binary, [], {
    cwd: dir, stdio: "ignore",
    env: { PATH: process.env.PATH, HOME: dir, XDESK_ADDR: addr, XDESK_DISABLE_TURN: "true", XDESK_SETUP_TOKEN: setupToken, XDESK_DB_PATH: join(dir, "test.db") },
  });
  browser = await chromium.launch();
  const page = await browser.newPage({ ignoreHTTPSErrors: true, locale: "en-US" });
  const url = "https://" + addr;
  for (let i = 0; i < 100; i++) {
    if (server.exitCode !== null) throw new Error("local server exited during startup");
    if (await page.request.get(url, { timeout: 500 }).then(r => r.ok(), () => false)) break;
    await delay(100);
  }
  await exercise(page, url);
  console.log("HTTPS account setup, CSP, TOTP, recovery login and disable passed.");
} finally {
  if (server && server.exitCode === null && server.kill()) await once(server, "exit");
  await browser?.close();
  await rm(dir, { recursive: true, force: true });
}
