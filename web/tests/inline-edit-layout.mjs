// Run after npm run build with the same Playwright setup as i18n-layout.mjs.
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
    import { useState } from "react";
    import { createRoot } from "react-dom/client";
    import { DeviceCard } from "./src/components/devices/DeviceCard";
    import { AdminServerSection } from "./src/components/account/AdminServerSection";
    import { setLanguage } from "./src/i18n";
    setLanguage(document.documentElement.lang);
    const device = { id: "local", name: "Workstation", os: "darwin", codecs: "h264", online: true };
    function Fixture() {
      const [menu, setMenu] = useState(false);
      const [renaming, setRenaming] = useState(false);
      return <DeviceCard device={device} localDeviceId="local" mode="desktop" renaming={renaming}
        menuOpen={menu} onMenuChange={setMenu} onStartRename={() => { setMenu(false); setRenaming(true); }}
        onRenameCancel={() => setRenaming(false)} onRegisterEl={() => {}} onSaveEdit={async edit => { window.deviceEdit = edit; }} />;
    }
    createRoot(document.querySelector("#root")).render(<>
      <Fixture />
      <div className="settings-page"><AdminServerSection currentUserId="1" /></div>
    </>);
  ` },
});
const browser = await chromium.launch({ executablePath: process.env.CHROMIUM_PATH });
try {
  for (const hasTouch of [false, true]) {
    const page = await browser.newPage({ hasTouch, reducedMotion: "reduce" });
    page.on("pageerror", error => console.error(error));
    page.setDefaultTimeout(3000);
    await page.route("**/*", route => {
      const { pathname, search } = new URL(route.request().url());
      if (pathname === "/api/admin/users/1/password") return route.fulfill({ json: { ok: true } });
      if (pathname === "/api/admin/users") return route.fulfill({ json: { users: [{ id: "1", username: "admin" }] } });
      if (pathname === "/api/admin/settings") return route.fulfill({ json: {} });
      return route.fulfill({ contentType: "text/html", body:
        `<!doctype html><html lang="${search.slice(1)}"><style>${css}</style><body class="p-4"><div id="root"></div></body></html>` });
    });
    for (const lang of ["en-US", "zh-CN"]) {
      await page.goto("http://localhost/?" + lang);
      await page.addScriptTag({ content: fixture.outputFiles[0].text });
      await page.locator("[aria-haspopup=menu]").first().click();
      await page.getByRole("menuitem", { name: /^(rename|重命名)$/i }).click();
      const name = page.locator(".device-heading input");
      assert.equal(await name.inputValue(), "Workstation");
      await name.focus();
      for (const dark of [false, true]) {
        await page.evaluate(value => document.documentElement.classList.toggle("dark", value), dark);
        await page.evaluate(() => Promise.all(document.getAnimations().map(a => a.finished)));
        await name.evaluate(el => {
          const style = getComputedStyle(el);
          const rect = el.getBoundingClientRect();
          const meta = el.parentElement.nextElementSibling.getBoundingClientRect();
          if (rect.height !== 28 || rect.bottom > meta.top || style.borderWidth !== "1px" ||
              style.boxShadow.includes("4px")) throw Error([rect.height, meta.top - rect.bottom, style.borderColor, style.boxShadow]);
        });
      }
      await name.fill("Discard this edit");
      await name.press("Escape");
      await name.waitFor({ state: "detached" });
      assert.equal(await page.evaluate(() => window.deviceEdit), undefined);
      await page.locator("[aria-haspopup=menu]").first().click();
      await page.getByRole("menuitem", { name: /^(rename|重命名)$/i }).click();
      assert.equal(await name.inputValue(), "Workstation");
      await name.fill("  Updated workstation  ");
      await name.press("Enter");
      assert.deepEqual(await page.evaluate(() => window.deviceEdit), { name: "Updated workstation" });
      await page.locator("button:has(.lucide-key-round)").click();
      for (const width of [320, 360, 900]) {
        await page.setViewportSize({ width, height: 740 });
        const sizes = await page.locator(".settings-page input[type=password]").last().evaluate(input => {
          const row = input.parentElement;
          const box = row.getBoundingClientRect();
          return Array.from(row.children, el => {
            const rect = el.getBoundingClientRect();
            if (rect.top !== box.top || rect.right > box.right + 1 || rect.right > innerWidth ||
                (el.matches("button") && getComputedStyle(el).whiteSpace !== "nowrap")) throw Error(el.outerHTML);
            return [rect.width, rect.height];
          });
        });
        const height = hasTouch ? 40 : 28;
        assert.deepEqual(sizes.map(s => s[1]), [height, height, height]);
        if (width === 900) assert.equal(sizes[0][0], 160);
      }
      const password = page.locator(".settings-page input[type=password]").last();
      const confirm = password.locator("..").getByRole("button").first();
      await password.fill("123");
      await confirm.click();
      const error = page.locator(".settings-page [role=alert]");
      await error.waitFor();
      await password.fill("fixture-only");
      await confirm.click();
      const success = page.locator(".settings-page [role=status]");
      await success.waitFor();
      assert.equal(await error.count(), 0);
      assert.match(await success.innerText(), /Password reset|已重置该用户密码/);
    }
    await page.close();
  }
  console.log("Passed inline rename and password reset layouts.");
} finally {
  await browser.close();
}
