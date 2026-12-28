// Run with the same Playwright setup as startup-ui.mjs.
import assert from "node:assert/strict";
import { createRequire } from "node:module";
import { build } from "esbuild";

const { chromium } = createRequire(import.meta.url)("playwright");
const fixture = await build({
  bundle: true,
  write: false,
  jsx: "automatic",
  define: { "process.env.NODE_ENV": '"production"', "import.meta.env": "{}" },
  stdin: {
    resolveDir: process.cwd(),
    loader: "jsx",
    contents: `
      import { createRoot } from "react-dom/client";
      import { PortForwardPage } from "./src/pages/PortForwardPage";
      import { openAccountSync } from "./src/lib/accountSync";
      import { setLanguage } from "./src/i18n";
      setLanguage("en-US");
      let template = { id: "rule", name: "Test rule", device_id: "host", protocol: "tcp",
        local_port: 5353, target_host: "", target_port: 53, rev: 1, created_at: 1 };
      let running = true;
      let override = null;
      window.operations = [];
      window.__TAURI_INTERNALS__ = { async invoke(name, { command }) {
        if (name !== "port_forward_request") return null;
        switch (command.action) {
          case "status": return [{ ...template, local_port: override ?? template.local_port,
            active_connections: 0, listening: running, local_port_override: override }];
          case "disable": operations.push("disable"); running = false; break;
          case "reconcile": break;
          case "configure_runtime":
            override = command.options.local_port_override;
            operations.push(["configure", override]);
            break;
          case "enable":
            operations.push(["enable", template.protocol, override]);
            running = true;
            break;
        }
      }};
      openAccountSync("https://desk.test", "owner", {
        async fetch() {
          return { sync_rev: template.rev, preferences: {}, device_preferences: [], port_forward_rules: [template] };
        },
        async forward(method, fields) {
          operations.push([method, fields.protocol]);
          template = { ...template, ...fields, rev: template.rev + 1 };
          return { id: template.id, sync_rev: template.rev };
        },
      });
      createRoot(document.getElementById("root")).render(<PortForwardPage mode="desktop"
        device={{ id: "host", name: "Test host", os: "linux", online: true }} initialTool="port_forward" onClose={() => {}} />);
    `,
  },
});
const browser = await chromium.launch({ executablePath: process.env.CHROMIUM_PATH });
try {
  const page = await browser.newPage({ locale: "en-US" });
  page.setDefaultTimeout(4000);
  await page.route("**/*", route => route.fulfill({
    contentType: "text/html",
    body: '<!doctype html><div id="root"></div>',
  }));
  await page.goto("http://localhost/");
  await page.addScriptTag({ content: fixture.outputFiles[0].text });
  await page.getByRole("button", { name: "Rule actions" }).click();
  await page.getByRole("menuitem", { name: "Edit" }).click();
  await page.getByRole("radio", { name: "UDP" }).click();
  await page.getByLabel("Local listener port override").fill("8053");
  await page.getByRole("button", { name: "Save", exact: true }).click();
  await page.waitForFunction(() => window.operations.length === 4);
  assert.deepEqual(await page.evaluate(() => window.operations), [
    "disable", ["PATCH", "udp"], ["configure", 8053], ["enable", "udp", 8053],
  ]);
  console.log("Editing a running rule applies the new protocol and port override before re-enabling.");
} finally {
  await browser.close();
}
