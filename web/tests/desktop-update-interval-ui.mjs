import assert from "node:assert/strict";
import { buildFixture, launchBrowser } from "./ui-fixture.mjs";

const fixture = await buildFixture(`
    import { createRoot } from "react-dom/client";
    import { AppShell } from "./src/components/AppShell";
    import { LoginPage } from "./src/pages/LoginPage";
    import { setLanguage } from "./src/i18n";
    setLanguage("en-US");
    const important = location.search === "?important";
    const linuxLogin = location.search === "?linux-login";
    window.releaseChecks = 0;
    window.allowImportantPrompt = false;
    window.importantChecks = 0;
    window.installRequests = [];
    window.__TAURI_INTERNALS__ = { invoke: async (command, args) => {
      if (command === "plugin:event|listen") throw new Error("Events unavailable");
      if (command === "install_update") {
        window.installRequests.push(args);
        return linuxLogin && window.installRequests.length > 1;
      }
      if (command === "can_prompt_important_update") {
        window.importantChecks++;
        return window.allowImportantPrompt;
      }
      if (command !== "check_update") return null;
      window.releaseChecks++;
      const updated_at = "2026-12-24T00:00:00Z";
      return {
        tag_name: !linuxLogin && !important && window.releaseChecks === 1 ? "v0.1.0" : "v99.0.0",
        important,
        manifest: important ? "{invalid cached manifest" : undefined,
        important_reason: important ? "Test crash fix" : undefined,
        installer_suffix: linuxLogin ? ".deb" : undefined,
        assets: linuxLogin ? [
          { name: "XDesk-amd64.deb", download_url: "https://example.test/XDesk-amd64.deb", updated_at },
          { name: "SHA256SUMS-linux.txt", updated_at },
        ] : [
          { name: "XDesk-setup.exe", download_url: "https://example.test/installer.exe", updated_at },
          { name: "SHA256SUMS-windows.txt", updated_at },
        ],
      };
    } };
    createRoot(document.querySelector("#root")).render(
      linuxLogin ? (
        <LoginPage mode="desktop" theme="system" checkingHealth={false}
          health={{ initialized: true, registration_open: true, version: "1.0.0" }} />
      ) : <AppShell mode="desktop" activeTab="devices" theme="system" devices={[]}
          health={{ version: "v1.2.3+" + "b".repeat(64), build_sha256: "a".repeat(64), rttMs: 24 }} />
    );
  `);

const browser = await launchBrowser();
try {
  const page = await browser.newPage({ userAgent: "Windows NT 10.0" });
  await page.route("**/*", route => route.fulfill({ contentType: "text/html", body: '<div id="root"></div>' }));
  await page.clock.install({ time: new Date("2026-12-24T00:00:00Z") });
  await page.goto("http://localhost/");
  await page.addScriptTag({ content: fixture.outputFiles[0].text });
  const sidebar = page.locator("aside");
  await sidebar.getByText("24 ms", { exact: true }).waitFor();
  assert.doesNotMatch(await sidebar.evaluate(el => el.outerHTML), /aaaaaaaa|bbbbbbbb|sha-?256|vv1\.2\.3/i);
  assert.equal(await sidebar.locator('[data-tip="Server online · v1.2.3 · 24 ms"]').count(), 2);
  const waitForChecks = count => page.waitForFunction(expected => window.releaseChecks === expected, count);
  await waitForChecks(1);
  await page.clock.fastForward(59 * 60 * 1000);
  await page.evaluate(() => window.dispatchEvent(new Event("focus")));
  assert.equal(await page.evaluate(() => window.releaseChecks), 1);
  await page.clock.fastForward(60 * 1000);
  await waitForChecks(2);
  const notice = page.locator("aside").getByRole("button", { name: "v99.0.0 · Update", exact: true });
  await notice.waitFor();
  assert.equal(await page.getByRole("dialog").count(), 0, "hourly checks must not open the update dialog");

  await page.clock.setSystemTime(new Date("2026-12-24T02:01:00Z"));
  await page.evaluate(() => {
    window.dispatchEvent(new Event("focus"));
    document.dispatchEvent(new Event("visibilitychange"));
  });
  await waitForChecks(3);
  await notice.click();
  await page.getByRole("dialog").waitFor();

  await page.goto("http://localhost/?important");
  await page.addScriptTag({ content: fixture.outputFiles[0].text });
  await page.waitForFunction(() => window.importantChecks > 0);
  assert.equal(await page.getByRole("dialog").count(), 0, "a live stream suppresses important prompts");
  await page.evaluate(() => {
    window.allowImportantPrompt = true;
    window.dispatchEvent(new Event("focus"));
  });
  const importantDialog = page.getByRole("dialog");
  await importantDialog.getByText("Important update", { exact: true }).waitFor();
  await importantDialog.getByText("Test crash fix", { exact: true }).waitFor();
  await importantDialog.getByRole("button", { name: "Later", exact: true }).click();
  await importantDialog.waitFor({ state: "hidden" });
  await page.reload();
  await page.addScriptTag({ content: fixture.outputFiles[0].text });
  await notice.waitFor();
  await page.evaluate(() => {
    window.allowImportantPrompt = true;
    window.dispatchEvent(new Event("focus"));
  });
  assert.equal(await page.getByRole("dialog").count(), 0);
  assert.equal(await page.evaluate(() => window.importantChecks), 0, "the version was already shown");
  await notice.click();
  await importantDialog.waitFor();
  const desktopInstall = importantDialog.getByRole("button", { name: "Update now" });
  const installError = importantDialog.getByRole("alert");
  await desktopInstall.click();
  await installError.waitFor();
  await page.clock.fastForward(2000);
  await desktopInstall.click();
  await page.waitForFunction(() => window.installRequests.length === 2);
  await installError.waitFor();
  await page.clock.fastForward(1500);
  assert.ok(await installError.isVisible(), "The first timer must not clear the retry error");
  await page.clock.fastForward(1600);
  await installError.waitFor({ state: "hidden" });
  console.log("Verified hourly checks, postponing important prompts during streams, and one automatic prompt per version.");

  const login = await browser.newPage({ userAgent: "Mozilla/5.0 (X11; Linux x86_64)" });
  login.setDefaultTimeout(4000);
  await login.addInitScript(() => Object.defineProperty(navigator, "platform", { value: "Linux x86_64" }));
  await login.route("**/*", route => route.fulfill({ contentType: "text/html", body: '<div id="root"></div>' }));
  await login.clock.install();
  await login.goto("http://localhost/?linux-login");
  await login.addScriptTag({ content: fixture.outputFiles[0].text });
  await login.getByRole("button", { name: "Check for updates", exact: true }).click();
  const install = login.getByRole("button", { name: "Update to 99.0.0", exact: true });
  await install.click();
  const failed = login.getByRole("status").filter({ hasText: "Update failed" });
  await failed.waitFor();
  await login.clock.fastForward(3100);
  await failed.waitFor({ state: "hidden" });
  assert.equal(await install.isEnabled(), true);
  await install.click();
  const handoff = login.getByRole("status").filter({ hasText: "Continue in the system installer." });
  await handoff.waitFor();
  await login.clock.fastForward(3000);
  assert.equal(await handoff.isVisible(), true);
  assert.equal(await install.isEnabled(), true);
  assert.deepEqual(await login.evaluate(() => window.installRequests), [
    { url: "https://example.test/XDesk-amd64.deb", preview: false },
    { url: "https://example.test/XDesk-amd64.deb", preview: false },
  ]);
  console.log("Verified that Linux login updates can be retried and hand off to the system installer.");
} finally {
  await browser.close();
}
