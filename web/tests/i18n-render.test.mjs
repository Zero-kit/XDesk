import assert from "node:assert/strict";
import test from "node:test";
import { createElement } from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { createServer } from "vite";
import { DEFAULT_PREFS } from "../src/lib/prefs.ts";

test("mounted page modules render both languages without reloading the catalogs", async () => {
  const vite = await createServer({
    server: { middlewareMode: true, hmr: false, ws: false, watch: null },
    optimizeDeps: { noDiscovery: true },
    logLevel: "error",
  });
  try {
    const i18n = await vite.ssrLoadModule("/src/i18n/index.ts");
    const { DEFAULT_HOST_CONFIG } = await vite.ssrLoadModule("/src/lib/prefs.ts");
    const cases = [
      ["components/AppShell", "我的设备", "My devices"],
      ["pages/LoginPage", "登录", "Sign in"],
      ["pages/DevicesPage", "暂无已注册设备", "No registered devices"],
      ["pages/StreamInputPage", "省流", "Data saver"],
      ["pages/LocalHostPage", "被控安全与无人值守", "Host security &amp; unattended access"],
      ["pages/AuditLogsPage", "导出 CSV", "Export CSV"],
      ["pages/AccountPage", "会话与安全", "Sessions and security"],
    ];
    const props = {
      theme: "system", devices: [], activeTab: "devices", health: null,
      config: DEFAULT_HOST_CONFIG, prefs: DEFAULT_PREFS, user: { id: 1, username: "demo" },
    };
    for (const [path, zh, en] of cases) {
      const component = (await vite.ssrLoadModule("/src/" + path + ".tsx"))[path.split("/").pop()];
      // Let the UI primitives initialize in server-rendering mode before providing the language target.
      globalThis.document = { documentElement: {} };
      for (const mode of ["web", "desktop"]) {
        for (const lang of ["en-US", "zh-CN"]) {
          i18n.setLanguage(lang);
          const html = renderToStaticMarkup(createElement(component, { ...props, mode }));
          if (["pages/LoginPage", "components/AppShell", "pages/AccountPage"].includes(path)) {
            const trigger = lang === "zh-CN" ? 'aria-label="界面语言"' : 'aria-label="Language"';
            assert.equal(html.includes(trigger), path !== "pages/AccountPage");
          }
          if (path === "pages/AccountPage") {
            // Session rows mount only after selecting this tab (covered by session-ui).
            assert.ok(!html.includes(i18n.tr("signedInSessions")));
          }
          if (path === "pages/LoginPage") {
            const online = rttMs => renderToStaticMarkup(createElement(component, { ...props, mode, health: { rttMs } }));
            assert.ok(online(undefined).includes(i18n.tr("online")));
            assert.doesNotMatch(online(undefined), /12\s*ms/);
            assert.ok(online(0).includes(i18n.tr("onlineMs", 0)));
          }
          assert.ok(html.includes(lang === "zh-CN" ? zh : en), path + " " + lang);
          if (lang === "en-US") assert.doesNotMatch(html.replaceAll("简体中文", ""), /\p{Script=Han}/u, path);
        }
      }
      delete globalThis.document;
    }
  } finally {
    delete globalThis.document;
    await vite.close();
  }
});
