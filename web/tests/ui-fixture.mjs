import { readdirSync, readFileSync } from "node:fs";
import { chromium } from "playwright";
import { build } from "esbuild";

export function launchBrowser() {
  return chromium.launch({ executablePath: process.env.CHROMIUM_PATH });
}

export function productionCSS() {
  const assets = "../server/internal/webui/dist/assets/";
  const file = readdirSync(assets).find(name => /^index-.*\.css$/.test(name));
  if (!file) throw new Error("Run npm run build before layout tests");
  return readFileSync(assets + file, "utf8");
}

export function buildFixture(contents, options = {}) {
  return build({
    bundle: true,
    write: false,
    jsx: "automatic",
    define: { "process.env.NODE_ENV": '"production"', "import.meta.env": "{}" },
    stdin: { resolveDir: process.cwd(), loader: "jsx", contents },
    ...options,
  });
}
