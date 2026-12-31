// Run against the standalone product page with a local release fixture only.
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { launchBrowser } from "./ui-fixture.mjs";

const browser = await launchBrowser();
try {
  const page = await browser.newPage({ locale: "en-US", colorScheme: "light", reducedMotion: "reduce" });
  page.setDefaultTimeout(4000);
  const errors = [];
  page.on("pageerror", err => errors.push(err.message));
  const releases = "https://github.com/Zero-kit/XDesk/releases";
  const checksum = "Ab29F081c01De345".repeat(4);
  const catalog = (tag, prerelease) => ({ schema: 1, releases: [{
    tag_name: tag, prerelease, published_at: "2026-01-01T00:00:00Z",
    html_url: releases + "/tag/" + tag,
    assets: [
      "XDesk_" + tag.slice(1) + "_aarch64.dmg", "XDesk-" + tag.slice(1) + "-1.x86_64.rpm",
      "XDesk_" + tag.slice(1) + "_x64-setup.exe",
      ...(prerelease ? [] : ["XDesk-android-" + tag + ".apk"]),
      "xdesk-server-linux-amd64", "xdesk-server-linux-arm64", "xdesk-server-windows-amd64.exe",
      "XDesk_1.2.2_aarch64.dmg", "XDesk-1.2.3-dev.3-1.x86_64.rpm",
    ].map((name, i) => ({ name, size: 28426300, browser_download_url: releases + "/download/" + tag + "/" + name,
      digest: i === 5 ? undefined : i === 6 ? "sha256:too-short" : "sha256:" + (i === 0 ? checksum : String(i).repeat(64)) })),
  }] });
  const html = readFileSync(new URL("../../site/index.html", import.meta.url), "utf8").replace(
    "<body>", '<body><script>document.body.dataset.initialTheme = document.documentElement.className;</script>',
  ).replace("\nservices:\n", "\n# <span data-fixture> & sample\nservices:\n");
  await page.route("**/*", route => {
    const { origin, pathname } = new URL(route.request().url());
    if (origin !== "http://localhost") return route.abort();
    if (pathname === "/") return route.fulfill({ contentType: "text/html", body: html });
    if (pathname === "/assets/devices.png") return route.fulfill({ path: "../docs/media/devices-v0.6.1.png" });
    if (pathname.endsWith(".png")) return route.fulfill({ path: "public/favicon.png" });
    if (pathname.startsWith("/manifest-v2-")) return route.fulfill({ status: 404 });
    if (pathname === "/manifest-stable.json") return route.fulfill({ json: catalog("v1.2.3", false) });
    if (pathname === "/manifest-preview.json") {
      return route.fulfill({ json: catalog("v1.2.4-dev.20261227.0123456789abcdef0123456789abcdef", true) });
    }
    return route.abort();
  });
  await page.addInitScript(() => {
    localStorage.setItem("xdesk_site_theme", "dark");
    Object.defineProperty(AbortSignal, "timeout", { value: undefined });
    Object.defineProperty(navigator, "clipboard", { value: {
      writeText: async value => { document.body.dataset.copied = value; },
    } });
  });
  await page.goto("http://localhost/#docs/ops");
  assert.equal(await page.locator("body").getAttribute("data-initial-theme"), "dark");
  await page.locator('[data-theme="system"]').click();
  assert.equal(await page.locator("html").evaluate(el => el.classList.contains("dark")), false);
  await page.emulateMedia({ colorScheme: "dark" });
  await page.waitForSelector("html.dark");
  await page.locator('[data-theme="light"]').click();
  assert.equal(await page.locator("html").evaluate(el => el.classList.contains("dark")), false);
  const copy = page.locator("#doc-content .code-copy");
  const idle = JSON.parse(readFileSync(new URL("../../docs/media/server-idle-dev3.json", import.meta.url), "utf8"));
  for (const lang of ["zh", "en"]) {
    await page.locator('[data-lang="' + lang + '"]').click();
    const measurement = await page.locator(".measurement").textContent();
    assert.ok(measurement.includes(idle.build.version));
    assert.ok(measurement.includes((idle.rss.median_kib / 1024).toFixed(2) + " MiB"));
    assert.match(measurement, lang === "zh" ? /长稳待测/ : /endurance tests are pending/);
    assert.equal(await page.locator(".measurement a").getAttribute("href"), "./assets/server-idle-dev3.json");
    await copy.click();
    assert.equal(await page.locator("body").getAttribute("data-copied"), 'sqlite3 data/xdesk.db ".backup data/xdesk-backup.db"');
    await page.evaluate(() => delete document.body.dataset.copied);
  }
  await page.evaluate(() => {
    navigator.clipboard.writeText = async () => { throw new Error("denied"); };
    document.execCommand = command => {
      if (command !== "copy" || !(document.activeElement instanceof HTMLTextAreaElement)) return false;
      document.body.dataset.fallbackCopied = document.activeElement.value;
      return true;
    };
  });
  await copy.click();
  assert.match(await page.locator("#toast").innerText(), /Copied to clipboard/);
  assert.equal(await page.locator("body").getAttribute("data-fallback-copied"), 'sqlite3 data/xdesk.db ".backup data/xdesk-backup.db"');
  assert.equal(await page.locator("textarea").count(), 0);
  assert.equal(await copy.evaluate(el => document.activeElement === el), true);
  await page.evaluate(() => { document.execCommand = () => { throw new Error("denied"); }; });
  await copy.click();
  assert.match(await page.locator("#toast").innerText(), /Clipboard unavailable/);
  assert.equal(await page.locator("textarea").count(), 0);
  for (const lang of ["zh", "en"]) {
    await page.locator('[data-lang="' + lang + '"]').click();
    await page.evaluate(() => navigate("docs", "deploy"));
    const instructions = await page.locator("#doc-content").innerText();
    assert.match(instructions, /\[setup\]/);
    assert.match(instructions, /XDESK_SETUP_TOKEN/);
    assert.match(instructions, /XDESK_INSTALLERS_DIR/);
    assert.match(instructions, /xdesk-server:1\.2\.3/);
    const snippets = await page.locator("#doc-content pre").allTextContents();
    assert.ok(snippets.some(snippet => snippet.includes("# <span data-fixture> & sample")));
    assert.equal(await page.locator("#doc-content [data-fixture]").count(), 0);
  }
  await page.locator('[data-nav="home"]').click();
  assert.equal(await page.locator(".hero .measurement").count(), 0);
  assert.equal(await page.locator("#everyday-access .card").count(), 3);
  assert.doesNotMatch(await page.locator("#everyday-access").innerText(), /AV1|144 FPS|HDR10/);
  const matrix = page.locator(".matrix-panel");
  assert.equal(await matrix.evaluate(el => el.open), false);
  await matrix.locator("summary").click();
  await page.locator("#matrix-body tr").first().waitFor();
  await matrix.locator("summary").click();
  const wall = page.locator("#pane-wall img");
  const fallback = page.locator("#wall-fallback");
  await wall.waitFor();
  assert.ok(await wall.evaluate(el => el.naturalWidth > 0));
  assert.ok(await fallback.isHidden());
  for (const tab of ["compose", "run", "bin"]) {
    await page.locator('[data-deploy-tab="' + tab + '"]').click();
    const code = await page.locator("#deploy-code-body").textContent();
    assert.match(code, /XDESK_TURN_DENY_PRIVATE=true/);
    assert.match(code, /XDESK_DISABLE_TURN=true/);
    assert.doesNotMatch(code, /49152|8080\/udp/);
    assert.doesNotMatch(code, /XDESK_PUBLIC_HOST=desk.example.com/);
    if (tab !== "bin") {
      assert.match(code, /-o 10001 -g 10001/);
      assert.match(code, /xdesk-server:1\.2\.3/);
    }
  }
  assert.equal(await page.locator("#port-body tr").count(), 1);
  await page.locator('[data-network="standard"]').click();
  assert.equal(await page.locator("#port-body tr").count(), 3);
  for (const tab of ["compose", "run"]) {
    await page.locator('[data-deploy-tab="' + tab + '"]').click();
    const code = await page.locator("#deploy-code-body").innerText();
    assert.match(code, /49152-49252/);
    assert.doesNotMatch(code, /XDESK_DISABLE_TURN=true/);
  }
  await page.locator('[data-network="minimal"]').click();
  await page.locator('[data-nav="download"]').click();
  await page.getByText("XDesk_1.2.3_aarch64.dmg").waitFor();
  await page.getByText("XDesk-1.2.3-1.x86_64.rpm").waitFor();
  assert.doesNotMatch(await page.locator("#dl-grid").innerText(), /1\.2\.2|1\.2\.3-dev/);
  await page.evaluate(() => { navigator.clipboard.writeText = async value => { document.body.dataset.copied = value; }; });
  const downloads = page.locator("#dl-grid");
  for (const lang of ["zh", "en"]) {
    await page.locator('[data-lang="' + lang + '"]').click();
    assert.doesNotMatch(await downloads.innerText(), /sha-?256|Ab29F081/i);
    assert.equal(await downloads.locator(".dl-verify").count(), 5, "Only complete checksums have a disclosure");
    assert.equal(await downloads.locator(".dl-digest:visible").count(), 0);
    const instructions = page.locator(".dl-instructions");
    assert.equal(await instructions.locator("pre").isVisible(), false);
    await instructions.locator("summary").click();
    assert.match(await instructions.innerText(), /SHA-256/);
    assert.ok(await instructions.locator("pre").isVisible());
    await instructions.locator("summary").click();
    const file = downloads.locator(".dl-asset").filter({ hasText: "XDesk_1.2.3_aarch64.dmg" });
    const toggle = file.getByRole("button", { name: lang === "zh" ? /^校验信息/ : /^Checksum/ });
    await toggle.click();
    assert.equal(await toggle.getAttribute("aria-expanded"), "true");
    assert.equal(await downloads.locator(".dl-digest:visible").count(), 1);
    assert.deepEqual(await file.locator("code span").allTextContents(), checksum.match(/.{8}/g));
    await file.getByRole("button", { name: lang === "zh" ? /^复制 SHA-256/ : /^Copy SHA-256/ }).click();
    assert.equal(await page.locator("body").getAttribute("data-copied"), checksum);
    await page.evaluate(() => delete document.body.dataset.copied);
    await toggle.click();
    assert.equal(await toggle.getAttribute("aria-expanded"), "false");
    assert.equal(await file.locator("code").isVisible(), false);
    assert.equal(await file.getByRole("link").getAttribute("href"), releases + "/download/v1.2.3/XDesk_1.2.3_aarch64.dmg");
  }
  await page.locator('[data-channel="preview"]').click();
  assert.match(await page.locator("#dl-ver-label").innerText(), /^v1\.2\.4-dev\./);
  const timeout = await page.evaluate(async () => {
    const { fetch, setTimeout, clearTimeout } = window;
    let timer;
    let aborted = false;
    let cleared = false;
    window.setTimeout = (callback, delay, ...args) => {
      if (delay !== 8000) return setTimeout(callback, delay, ...args);
      timer = setTimeout(callback, 0, ...args);
      return timer;
    };
    window.clearTimeout = id => {
      if (id === timer && timer !== undefined) cleared = true;
      clearTimeout(id);
    };
    window.fetch = (_, { signal }) => new Promise((_, reject) => {
      signal.addEventListener("abort", () => {
        aborted = true;
        reject(signal.reason);
      }, { once: true });
    });
    try {
      const releases = await loadManifest("stable");
      return { aborted, cleared, releases };
    } finally {
      Object.assign(window, { fetch, setTimeout, clearTimeout });
    }
  });
  assert.deepEqual(timeout, { aborted: true, cleared: true, releases: [] });
  for (const lang of ["zh", "en"]) {
    await page.locator('[data-lang="' + lang + '"]').click();
    for (const tab of ["home", "docs", "download"]) {
      await page.locator('[data-nav="' + tab + '"]').click();
      for (const width of [320, 360, 390, 430, 640, 641, 768, 1024]) {
        await page.setViewportSize({ width, height: 740 });
        const label = lang + " " + tab + " at " + width;
        assert.equal(await page.evaluate(() => document.documentElement.scrollWidth), width, label);
        if (tab === "home") {
          const links = page.locator("#changelog-list a");
          assert.equal(await links.count(), 2);
          if (width <= 360) {
            assert.ok(await links.last().evaluate(el =>
              el.clientHeight > 40 && el.scrollWidth <= el.clientWidth + 1 &&
              el.getBoundingClientRect().right <= el.parentElement.getBoundingClientRect().right + 1
            ), label + " preview release label must wrap within its link");
          }
          for (const preview of ["wall", "hud", "tools", "arch"]) {
            await page.locator('[data-preview="' + preview + '"]').click();
            assert.ok(await page.locator(".preview-pane.active").evaluate(el => el.scrollWidth <= el.clientWidth + 1), label + " " + preview);
          }
          if (width === 1024) assert.ok((await links.first().boundingBox()).width < 450);
        }
        if (tab === "download") {
          assert.ok(await page.locator("[data-os-filter]").evaluateAll(buttons =>
            buttons.length === 6 && buttons.every(el => el.getBoundingClientRect().right <= innerWidth)), label);
          const toggle = downloads.locator(".dl-verify").first();
          await toggle.click();
          assert.ok(await downloads.locator(".dl-digest:visible code").evaluate(el =>
            el.scrollWidth <= el.clientWidth + 1 && el.getBoundingClientRect().right <= innerWidth), label + " SHA-256");
          await toggle.click();
        }
      }
    }
  }
  await page.locator('[data-os-filter="Android"]').click();
  assert.match(await page.locator("#dl-grid").innerText(), /No installer/);
  await page.route("**/assets/devices.png", route => route.abort());
  await page.reload();
  await page.locator('[data-nav="home"]').click();
  await fallback.waitFor();
  assert.ok(await wall.isHidden());
  for (const width of [320, 640, 641, 960, 961, 1280]) {
    await page.setViewportSize({ width, height: 740 });
    const columns = await fallback.evaluate(grid => {
      const cards = [...grid.children];
      if (cards.some(card => card.scrollWidth > card.clientWidth + 1)) return 0;
      return new Set(cards.map(card => card.getBoundingClientRect().left)).size;
    });
    assert.equal(columns, width <= 640 ? 1 : width <= 960 ? 2 : 3, "Device wall fallback at " + width);
  }
  assert.deepEqual(errors, []);
  for (const os of ["Windows", "macOS", "Linux"]) {
    await page.goto("http://localhost/#download/" + os);
    await page.locator('[data-os-filter="' + os + '"].active').waitFor({ timeout: 4000 });
    assert.ok(await page.locator("#view-download").isVisible());
  }
  await page.goto("http://localhost/#download/macOS/v1.2.3");
  await page.locator('#dl-grid a[href*="download/v1.2.3/"]').first().waitFor();
  assert.match(await page.locator("#docker-pull-cmd").innerText(), /:1\.2\.3$/);
  const previewTag = "v1.2.4-dev.20261227.0123456789abcdef0123456789abcdef";
  await page.goto("http://localhost/#download/macOS/" + previewTag);
  await page.locator('#dl-grid a[href*="download/' + previewTag + '/"]').first().waitFor();
  assert.ok((await page.locator("#docker-pull-cmd").innerText()).endsWith(":" + previewTag.slice(1)));
  await page.goto("http://localhost/#download/macOS/v1.2.4-dev.9");
  await page.getByText(/No installer was found for server v1.2.4-dev.9/).waitFor();
  assert.doesNotMatch(await page.locator("#dl-grid").innerText(), /source|build the client/);
  assert.equal(await page.locator("#dl-grid a").count(), 0);
  assert.ok(await page.locator("#docker-pull-cmd").isHidden());
  assert.equal(await page.locator("#dl-ver-label").innerText(), "v1.2.4-dev.9");
  await page.locator('[data-channel="stable"]').click();
  await page.locator('#dl-grid a[href*="download/v1.2.3/"]').first().waitFor();
  console.log("Verified site themes, responsive layouts, backup copy, permission denial, Docker settings and downloads.");
} finally {
  await browser.close();
}
