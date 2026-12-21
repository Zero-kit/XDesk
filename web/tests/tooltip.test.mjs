import assert from "node:assert/strict";
import { readdirSync, readFileSync } from "node:fs";
import { join } from "node:path";
import test from "node:test";
import ts from "typescript";
import { tooltipPlacement } from "../src/lib/menuPlacement.ts";

test("DOM controls avoid native titles and icon buttons provide a tooltip and accessible label", () => {
  const violations = [];
  const wrappers = new Set(["Button", "Select", "Input"]);
  for (const file of readdirSync("src", { recursive: true })) {
    if (!/\.[jt]sx$/.test(file)) continue;
    const source = ts.createSourceFile(file, readFileSync(join("src", file), "utf8"), ts.ScriptTarget.Latest, true);
    function visit(node) {
      if (ts.isJsxOpeningElement(node) || ts.isJsxSelfClosingElement(node)) {
        const tag = node.tagName.getText(source);
        if ((tag === "button" || tag === "Button") && ts.isJsxElement(node.parent)) {
          const children = node.parent.children.filter(c => !ts.isJsxText(c) || c.text.trim());
          const iconOnly = children.length > 0 && children.every(c =>
            (ts.isJsxSelfClosingElement(c) && /^[A-Z]/.test(c.tagName.getText(source))) || (ts.isJsxText(c) && /^[⌘↑↓⌫?]$/.test(c.text.trim())));
          if (iconOnly) {
            for (const name of ["data-tip", "aria-label"]) {
              if (!node.attributes.properties.some(p => ts.isJsxAttribute(p) && p.name.getText(source) === name)) {
                violations.push(file + ":" + (source.getLineAndCharacterOfPosition(node.getStart()).line + 1) + " missing " + name);
              }
            }
          }
        }
        if (tag !== "iframe" && (/^[a-z]/.test(tag) || wrappers.has(tag))) {
          for (const prop of node.attributes.properties) {
            if (ts.isJsxAttribute(prop) && prop.name.getText(source) === "title") {
              violations.push(file + ":" + (source.getLineAndCharacterOfPosition(prop.getStart()).line + 1));
            }
          }
        }
      }
      ts.forEachChild(node, visit);
    }
    visit(source);
  }
  assert.deepEqual(violations, []);
});

test("tooltip centers above, flips below and stays inside viewport gutters", () => {
  const place = (left, top) => tooltipPlacement({ left, right: left + 20, top, bottom: top + 20 }, 100, 30, 320, 240);
  assert.deepEqual(place(150, 100), { left: 110, top: 64 });
  assert.deepEqual(place(0, 0), { left: 8, top: 26 });
  assert.deepEqual(place(300, 220), { left: 212, top: 184 });
  assert.deepEqual(tooltipPlacement({ left: 0, right: 100, top: 0, bottom: 100 }, 84, 84, 100, 100), { left: 8, top: 8 });
});
