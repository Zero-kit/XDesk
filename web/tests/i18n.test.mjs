import test from "node:test";
import assert from "node:assert/strict";
import { readFileSync, readdirSync } from "node:fs";
import ts from "typescript";
import { catalog } from "../src/i18n/catalog.ts";
import { resolveLocale, translate } from "../src/i18n/index.ts";
import { serverMessage } from "../src/i18n/errors.ts";

test("each message has both languages and matching parameters", () => {
  for (const [key, [zh, en]] of Object.entries(catalog)) {
    assert.ok(zh.trim() && en.trim(), key);
    assert.doesNotMatch(en, /\p{Script=Han}/u, key);
    const params = s => (s.match(/\{\d+\}/g) || []).sort();
    assert.deepEqual(params(zh), params(en), key);
  }
  assert.equal(translate("en-US", "confirmAction", "Remove", "$1{0}"), "Remove “$1{0}”?");
  assert.equal(translate("zh-CN", "queued"), "等待");
  assert.equal(translate("en-US", "queued"), "Queued");
});

test("language follows the system unless explicitly selected", () => {
  assert.equal(resolveLocale("system", "zh-Hant-TW"), "zh-CN");
  assert.equal(resolveLocale("system", "fr-FR"), "en-US");
  assert.equal(resolveLocale("zh-CN", "en-US"), "zh-CN");
  assert.equal(resolveLocale("en-US", "zh-CN"), "en-US");
});

test("preference persists, storage changes update other windows and system changes respect overrides", async () => {
  const events = new EventTarget();
  const data = new Map();
  globalThis.document = { documentElement: {} };
  globalThis.window = Object.assign(events, {
    navigator: { language: "en-GB" },
    localStorage: {
      getItem: key => data.get(key),
      setItem: (key, value) => data.set(key, value),
    },
  });
  try {
    const first = await import("../src/i18n/index.ts?first");
    assert.equal(document.documentElement.lang, "en-US");
    let updates = 0;
    const off = first.subscribeLanguage(() => updates++);
    first.setLanguage("zh-CN");
    assert.equal(first.tr("queued"), "等待");
    const second = await import("../src/i18n/index.ts?second");
    assert.equal(second.languagePreference(), "zh-CN");
    events.dispatchEvent(new Event("languagechange"));
    assert.equal(second.locale(), "zh-CN");
    second.setLanguage("system");
    events.dispatchEvent(Object.assign(new Event("storage"), { key: "xdesk_language" }));
    assert.equal(first.tr("queued"), "Queued");
    window.navigator.language = "zh-CN";
    events.dispatchEvent(new Event("languagechange"));
    assert.equal(first.locale(), "zh-CN");
    assert.ok(updates >= 3);
    off();
  } finally {
    delete globalThis.document;
    delete globalThis.window;
  }
});

test("HTTP error codes have translations and unknown codes stay intact", () => {
  const dir = "../server/cmd/xdesk-server";
  for (const file of readdirSync(dir).filter(f => f.endsWith(".go"))) {
    const source = readFileSync(dir + "/" + file, "utf8");
    for (const [, code] of source.matchAll(/writeErr\(w, [^,]+, "([^"]+)"\)/g)) {
      assert.notEqual(serverMessage(code), code);
    }
  }
  assert.equal(serverMessage("future_code"), "future_code");
  assert.equal(serverMessage("constructor"), "constructor");
});

test("UI literals are localized and translation calls supply all parameters", () => {
  for (const file of readdirSync("src", { recursive: true })) {
    if (!/\.tsx?$/.test(file) || file.startsWith("i18n/")) continue;
    const source = ts.createSourceFile(file, readFileSync("src/" + file, "utf8"), ts.ScriptTarget.Latest, true);
    function visit(node) {
      if (ts.isStringLiteralLike(node) || ts.isTemplateLiteralToken(node) || ts.isJsxText(node)) {
        assert.doesNotMatch(node.text, /\p{Script=Han}/u, file + ": " + node.text);
      }
      if (ts.isCallExpression(node) && node.expression.getText(source) === "tr" && ts.isStringLiteral(node.arguments[0])) {
        const key = node.arguments[0].text;
        const params = new Set(catalog[key][0].match(/\{\d+\}/g) || []);
        assert.equal(node.arguments.length - 1, params.size, file + ": " + key);
      }
      ts.forEachChild(node, visit);
    }
    visit(source);
  }
});

test("host replies localize diagnostics while retaining codes and user text", async () => {
  const { localizeControl } = await import("../src/i18n/errors.ts");
  const packet = {
    message_code: "app_requested", message_args: ["示例 $1 {0}"],
    error_code: "files_disabled", text: "用户内容",
  };
  localizeControl(packet, "en-US");
  assert.equal(packet.message, "Launch requested · 示例 $1 {0}");
  assert.equal(packet.error, "File management and transfers are disabled on the host");
  assert.equal(packet.text, "用户内容");
  assert.equal(packet.error_code, "files_disabled");
  localizeControl(packet, "zh-CN");
  assert.equal(packet.message, "已发送启动请求 · 示例 $1 {0}");
  const legacy = { message: "unrecognized", error_code: "constructor", error: "unknown" };
  localizeControl(legacy, "en-US");
  assert.equal(legacy.message, "unrecognized");
  assert.equal(legacy.error, "unknown");
});
