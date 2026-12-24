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
  for (const [mode, label, key] of [
    ["files", "独立文件管理", 4],
    ["terminal", "独立远程终端", 5],
    ["workspace", "多屏同显", 6],
  ]) {
    const row = rows.find((x) => x[0] === label);
    assert(row && row[3].includes("操作") && row[4].includes("Alt + " + key));
    assert(card.includes('onOpenTool(d, "' + mode + '")'));
    assert(win.includes("cmdTool" + mode[0].toUpperCase() + mode.slice(1)));
    for (const src of [mac, linux, shell])
      assert(src.includes('"' + mode + '"'), mode);
  }
  const forwarding = rows.find((row) => row[0] === "本地 TCP 端口转发");
  assert(forwarding && forwarding[1].includes("设备工具"));
  assert.deepEqual(forwarding.slice(2, 5), ["桌面设备墙", "桌面设备墙", "桌面设备墙"]);
  assert.equal(forwarding[5], "暂不支持");
  assert(card.includes('onOpenTool(d, "port_forward")'));
  assert(shell.includes('"port_forward"'));
});
