import assert from "node:assert/strict";
import test from "node:test";
import { readFileSync, readdirSync } from "node:fs";
import { join, posix, sep } from "node:path";
import { fileURLToPath } from "node:url";
import ts from "typescript";

test("source imports are acyclic and logic does not depend on views", () => {
  const root = fileURLToPath(new URL("../src/", import.meta.url));
  const files = new Set(readdirSync(root, { recursive: true })
    .filter(path => /\.tsx?$/.test(path)).map(path => path.split(sep).join("/")));
  const visited = new Set();
  const stack = [];
  function visit(file) {
    assert.ok(!stack.includes(file), [...stack, file].join(" -> "));
    if (visited.has(file)) return;
    visited.add(file);
    stack.push(file);
    const source = readFileSync(join(root, file), "utf8");
    for (const { fileName } of ts.preProcessFile(source).importedFiles) {
      if (!fileName.startsWith(".")) continue;
      const base = posix.join(posix.dirname(file), fileName);
      const target = [base, ...[".ts", ".tsx", "/index.ts", "/index.tsx"].map(ext => base + ext)]
        .find(path => files.has(path));
      if (!target) continue;
      if (/^(lib|hooks)\//.test(file)) {
        assert.doesNotMatch(target, /^(pages|components)\//, file + " imports " + target);
      }
      visit(target);
    }
    stack.pop();
  }
  for (const file of files) visit(file);
});
