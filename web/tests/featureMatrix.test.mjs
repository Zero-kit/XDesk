import { test } from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";

const read = (path) =>
  readFileSync(new URL("../../" + path, import.meta.url), "utf8");

test("documented controller entries cover every platform", () => {
  const doc = read("docs/feature-matrix.md");
  assert.match(read("README.md"), /docs\/feature-matrix\.md/);
  const rows = doc
    .split("\n")
    .filter((line) => line.startsWith("|"))
    .map((line) =>
      line
        .slice(1, -1)
        .split("|")
        .map((x) => x.trim()),
    );
  assert.deepEqual(rows[0], [
    "功能",
    "Web / 桌面 WebView",
    "Windows 原生",
    "macOS 原生",
    "Linux 原生",
    "Android",
  ]);
  for (const cells of rows) {
    assert.equal(cells.length, 6);
    assert(cells.every(Boolean));
  }
  const viewer = "server/internal/viewer/";
  const win = read(viewer + "ui_windows_bar.go");
  const mac = read(viewer + "ui_darwin.m");
  const linux = read(viewer + "ui_linux.go");
  const ipc = read("client/src-tauri/src/local_ipc.rs");
  assert(ipc.includes("mode: crate::tool_window::ToolMode"));
  assert(ipc.includes("crate::tool_window::open_native_tool("));
  const shell = read("client/src-tauri/src/tool_window.rs");
  const card = read("web/src/components/devices/DeviceCard.tsx");
  const cardMenu = read("web/src/components/devices/DeviceActionMenu.tsx");
  assert(card.includes("onOpenTool={tool => onOpenTool(d, tool)}"));
  for (const [mode, label, key] of [
    ["files", "独立文件管理", 4],
    ["terminal", "独立远程终端", 5],
    ["workspace", "多屏同显", 6],
  ]) {
    const row = rows.find((x) => x[0] === label);
    assert(row && row[3].includes("操作") && row[4].includes("Alt + " + key));
    assert(mode === "workspace" ? cardMenu.includes('onOpenTool("workspace")') :
      card.includes('onOpenTool(d, "' + mode + '")'));
    assert(win.includes("cmdTool" + mode[0].toUpperCase() + mode.slice(1)));
    for (const src of [mac, linux, shell])
      assert(src.includes('"' + mode + '"'), mode);
  }
  const forwarding = rows.find((row) => row[0] === "本地 TCP / UDP 端口转发");
  assert(forwarding && forwarding[1].includes("设备工具"));
  assert.deepEqual(forwarding.slice(2, 5), ["桌面设备墙", "桌面设备墙", "桌面设备墙"]);
  assert.equal(forwarding[5], "暂不支持");
  assert(cardMenu.includes('onOpenTool("port_forward")'));
  assert(shell.includes('"port_forward"'));
});

test("Web, desktop and Android expose matching host shortcuts and refresh controls", () => {
  const doc = read("docs/feature-matrix.md");
  const mobile = "mobile/android/app/src/main/java/com/xdesk/mobile/stream/";
  const viewer = read("server/internal/viewer/native_shortcuts.go");
  const web = read("web/src/components/stream/StreamHudMenus.tsx");
  for (const [system, key] of [["windows", "WIN"], ["darwin", "MAC"], ["linux", "LINUX"]]) {
    const nativeCase = viewer.split('case "' + system + '"')[1].split(/\n\s*case "/)[0];
    const webMenu = web.split("const " + key + "_SHORTCUT_ITEMS")[1].split("];")[0];
    const nativeCombos = Array.from(nativeCase.matchAll(/Localized\([^\n]+?\), "[^"]*", "([^"]+)"/g), m => m[1]);
    const webCombos = Array.from(webMenu.matchAll(/combo: "([^"]+)"/g), m => m[1]);
    assert.ok(webCombos.length > 0);
    assert.deepEqual(nativeCombos, webCombos, system);
  }
  assert.match(doc, /常用快捷键 .*Ctrl\+Alt\+O → 常用快捷键 .*串流工具栏 → 常用快捷键/);
  assert.match(doc, /刷新画面 .*串流工具栏 → 显示与工具 → 刷新画面/);
  assert.match(doc, /本地截图 .*Ctrl\+Alt\+O → 本地截图 .*串流工具栏 → 显示与工具 → 本地截图/);
  assert.match(read("server/pkg/mobilecore/mobilecore.go"), /vs\.NativeShortcuts\(\)/);
  const activity = read(mobile + "StreamActivity.kt");
  assert.match(activity, /\.shortcutsJSON\(\)/);
  assert.match(activity, /\.sendShortcut\(combo\)/);
  assert.match(activity, /\.refreshStream\(\)/);
  assert.match(activity, /screenshot\.capture\(surfaceView,/);
  assert.match(read(mobile + "StreamScreenshot.kt"), /PixelCopy\.request\(view,/);
  assert.match(read("server/internal/viewer/ui_linux.c"), /xdeskLinuxScreenshot\(rendered/);
});

test("audit event categories and status colors agree on Android and Web", () => {
  const android = read("mobile/android/app/src/main/java/com/xdesk/mobile/ui/AuditLogsScreen.kt");
  const web = read("web/src/pages/AuditLogsPage.tsx");
  const events = (source, pattern) => Array.from(source.matchAll(pattern), ([, event, category, tone]) =>
    [event, category, tone === "online" ? "success" : tone]).sort();
  const webEvents = events(web, /"([a-z_.]+)": \{\s+get label\(\)[^\n]+\s+category: "(\w+)",\s+tone: "(\w+)"/g);
  assert.ok(webEvents.some(([event]) => event === "port_forward.enable"));
  assert.deepEqual(events(android, /"([a-z_.]+)" -> AuditMeta\([^\n]+?, "(\w+)", "(\w+)"\)/g), webEvents);
});
