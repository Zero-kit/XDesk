// Use the same module worker and CSP as the embedded Web client.
import assert from "node:assert/strict";
import { createHash } from "node:crypto";
import { readdirSync, readFileSync } from "node:fs";
import { buildFixture, launchBrowser } from "./ui-fixture.mjs";

const root = "../server/internal/webui/";
const assets = root + "dist/assets/";
const worker = readdirSync(assets).find(name => /^downloadHashWorker-.*\.js$/.test(name));
assert.ok(worker, "Run npm run build before the upload worker test");
const policy = readFileSync(root + "embed.go", "utf8").split("const contentSecurityPolicy = ")[1].split("\n\n")[0];
const csp = [...policy.matchAll(/"([^"]+)"/g)].map(m => m[1]).join("");
assert.match(csp, /worker-src 'self'/);
const fixture = await buildFixture(`
  import { Transfers } from "./src/lib/transfers.ts";
  window.Transfers = Transfers;
`, { format: "esm" });
const browser = await launchBrowser();
try {
  const page = await browser.newPage();
  let workers = 0;
  page.on("worker", () => workers++);
  await page.route("**/*", route => {
    const path = new URL(route.request().url()).pathname;
    const headers = { "Content-Security-Policy": csp };
    if (path === "/") return route.fulfill({ headers, contentType: "text/html",
      body: '<script type="module" src="/test.js"></script>' });
    if (path === "/test.js") return route.fulfill({ headers, contentType: "application/javascript", body: fixture.outputFiles[0].text });
    if (path === "/downloadHashWorker.ts") return route.fulfill({ headers, path: assets + worker, contentType: "application/javascript" });
    return route.abort();
  });
  await page.goto("http://localhost/");
  const size = 2 * 1024 ** 2 + 7;
  const result = await page.evaluate(size => new Promise((resolve, reject) => {
    const q = new window.Transfers();
    const file = new File([new Uint8Array(size).fill(73)], "sample");
    // The page must never read the file before the probe. A worker gets
    // its own structured clone with the native File.prototype.slice.
    file.slice = () => { throw new Error("unexpected main-thread read"); };
    const timer = setTimeout(() => reject(new Error("checksum timeout")), 5000);
    q.send = message => {
      const packet = JSON.parse(message);
      if (packet.type === "file.probe") {
        clearTimeout(timer);
        resolve(packet.sha256);
        queueMicrotask(() => q.dispose());
      } else if (packet.type === "file.cancel") reject(new Error("checksum failed"));
      return true;
    };
    q.add([{ file }]);
  }), size);
  assert.equal(workers, 1);
  assert.equal(result, createHash("sha256").update(Buffer.alloc(size, 73)).digest("hex"));
} finally {
  await browser.close();
}
