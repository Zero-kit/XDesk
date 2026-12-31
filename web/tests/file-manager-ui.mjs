// Run after npm run build with the same Playwright setup as i18n-layout.mjs.
import assert from "node:assert/strict";
import { buildFixture, launchBrowser, productionCSS } from "./ui-fixture.mjs";

const css = productionCSS();
const fixture = await buildFixture(`
    import { createRoot } from "react-dom/client";
    import { FileManager } from "./src/components/headless/FileManager";
    import { browseFolder, chooseFolder, joinLocalPath } from "./src/lib/localFiles";
    import { ToolFrame, useToolToast } from "./src/components/headless/ToolFrame";
    import { useRemoteFileBrowser } from "./src/hooks/useRemoteFileBrowser";
    import { decodeFileChunk, encodeFileChunk, FILE_DOWNLOAD } from "./src/lib/fileProtocol";
    import { sha256 } from "@noble/hashes/sha2";
    import { bytesToHex } from "@noble/hashes/utils";
    import { useEffect, useState } from "react";
    import { setLanguage } from "./src/i18n";
    setLanguage("en-US");
    import { folderArchive } from "./src/lib/folderArchive";
    window.folderArchive = folderArchive;
    window.joinLocalPath = joinLocalPath;
    window.writeTestDownload = async (local, name, signal, data = new Uint8Array([1])) => {
      const folder = await (local ? browseFolder("home") : chooseFolder());
      return folder.save(name, [data], signal);
    };
    window.sent = [];
    window.writes = [];
    window.writeOffsets = [];
    const readBlock = 384 * 1024;
    const dmgSize = readBlock + 32768 + 17;
    function dmgBytes(offset, length) {
      return Uint8Array.from({ length }, (_, i) => ((offset + i) * 31 + Math.floor((offset + i) / 1024)) % 256);
    }
    if (!location.search) window.__TAURI_INTERNALS__ = { invoke: async (cmd, args, options) => {
      const entries = [{name:"Documents",is_dir:true}, {name:"local.txt",is_dir:false,size:5}];
      if (window.testNativeReads) entries.push({name:"XDesk-test.dmg", is_dir:false, size:dmgSize});
      if(cmd === "local_browse" || cmd === "choose_local_folder") {
        const target = args?.target ?? "home";
        const path = {home:"/home/demo",desktop:"/home/demo/Desktop",downloads:"/home/demo/Downloads",documents:"/home/demo/Documents"}[target] ?? target;
        if (path === "/" && window.testDrives) return {id:0,path,parent:"",entries:[{name:"C:/",is_dir:true,size:0}]};
        if (path === "/missing") throw Error("missing");
        return {id:7,path,parent:path === "/" ? "" : path.slice(0,path.lastIndexOf("/")) || "/",entries};
      }
      if(cmd === "local_entries") return args.parts.length ? [] : entries;
      if (cmd === "local_read") {
        if (args.parts.at(-1) !== "XDesk-test.dmg") return new TextEncoder().encode("local").buffer;
        // On the macOS postMessage IPC path, Tauri serializes raw responses as byte arrays.
        const bytes = dmgBytes(args.offset, Math.min(window.testNativeReads === "array" ? 65539 : readBlock, dmgSize - args.offset));
        return window.testNativeReads === "array" ? Array.from(bytes) : bytes.buffer;
      }
      if(cmd === "local_pin") return 8;
      if(cmd === "local_unpin") return;
      if(cmd === "local_begin") { writes.push(args); return "tmp"; }
      if(cmd === "local_append") {
        if (window.failLocalWrite) throw new Error("Disk full");
        if (args instanceof Uint8Array) {
          const headers = options?.headers;
          if (headers?.["x-xdesk-file-key"] !== "tmp" ||
              !/^[0-9]+$/.test(headers["x-xdesk-file-grant"]) ||
              !/^[0-9]+$/.test(headers["x-xdesk-file-offset"])) throw new Error("Missing binary IPC headers");
          if (window.forceJSONFileWrite) return false;
          writeOffsets.push(Number(headers["x-xdesk-file-offset"]));
          writes.push(new TextDecoder().decode(args));
        } else {
          if (!window.forceJSONFileWrite || typeof args.offset !== "number") throw new Error("Unexpected JSON file block");
          writes.push(atob(args.data));
        }
        return true;
      }
      if(cmd === "local_finish") {
        if (window.failLocalWrite) throw new Error("Cleanup failed");
        writes.push(args.commit);
      }
    } };
    window.simulateDownload = (id, text) => {
      const bytes = new TextEncoder().encode(text);
      fs.receive({ type: "fs.file.start", id, name: "../wrong", size: bytes.length, chunks: 1, sha256: bytesToHex(sha256(bytes)) });
      fs.receive(decodeFileChunk(encodeFileChunk(FILE_DOWNLOAD, id, 0, bytes)));
    };
    function Demo() {
      const [policy, setPolicy] = useState({});
      window.setPolicy = setPolicy;
      const notice = useToolToast();
      const fs = useRemoteFileBrowser({
        sendCtrl: msg => !window.rejectSend && !!sent.push(typeof msg === "string" ? JSON.parse(msg) : decodeFileChunk(msg)),
        buffered: () => 0, showToast: notice.notify,
      });
      window.fs = fs;
      useEffect(() => fs.receive({ type:"fs.list.res", path: "D:/work", entries: [
        {name:"remote.txt",path:"D:/work/remote.txt",size:6,is_dir:false},
        {name:"Archive",path:"D:/work/Archive",size:0,is_dir:true},
      ] }), []);
      return <ToolFrame {...notice} status="connected" mode="desktop" initialTool="files" device={{name:"Demo",os:"windows",...policy}}>
        <FileManager connected fs={fs} deviceOs="windows" error={fs.fsError} notify={notice.notify} />
      </ToolFrame>;
    }
    createRoot(document.querySelector("#root")).render(<Demo />);
  `);
const browser = await launchBrowser();
async function openManager(hasTouch = false) {
  const page = await browser.newPage({ hasTouch, viewport: { width: 960, height: 600 } });
  page.setDefaultTimeout(4000);
  await page.route("**/*", (route) =>
    route.fulfill({
      contentType: "text/html",
      body: `<!doctype html><html lang="en"><style>${css}</style><body><div id="root" class="h-dvh flex flex-col"></div></body></html>`,
    }),
  );
  await page.goto("http://localhost/");
  await page.addScriptTag({ content: fixture.outputFiles[0].text });
  assert.deepEqual(await page.evaluate(() => [
    window.joinLocalPath(String.raw`C:\Users\Zero`, "report.txt"),
    window.joinLocalPath("C:/", "report.txt"),
    window.joinLocalPath(String.raw`\\server\share`, "report.txt"),
    window.joinLocalPath("/", "report.txt"),
  ]), [String.raw`C:\Users\Zero\report.txt`, "C:/report.txt", String.raw`\\server\share\report.txt`, "/report.txt"]);
  await page.evaluate(async () => {
    window.failLocalWrite = true;
    try {
      await window.writeTestDownload(true, "broken.txt", new AbortController().signal);
      throw new Error("Expected write failure");
    } catch (error) {
      if (!String(error).includes("Disk full")) throw error;
    } finally {
      window.failLocalWrite = false;
    }
  });
  return page;
}

try {
  const touch = await openManager(true);
  const terminal = touch.getByRole("button", { name: "Open terminal" });
  await terminal.waitFor();
  await touch.evaluate(() => window.setPolicy({ terminal_available: false }));
  await terminal.waitFor({ state: "detached" });
  assert.ok(await touch.getByRole("button", { name: "Open desktop" }).isVisible());
  await touch.evaluate(() => window.setPolicy({ terminal_available: true }));
  await terminal.waitFor();
  // Exercise actual OPFS writes, random-access reads and cleanup on abort and release.
  const spool = await touch.evaluate(async () => {
    const root = await navigator.storage.getDirectory();
    const names = async () => {
      const result = [];
      for await (const key of root.keys()) if (key.startsWith("xdesk-upload-")) result.push(key);
      return result;
    };
    const size = 9 * 1024 * 1024;
    const folder = {
      list: async () => [{ name: "sample", is_dir: false, size }],
      file: async () => new Blob([new Uint8Array(size)]),
    };
    const ac = new AbortController();
    let cancelled = false;
    try {
      await folderArchive(folder, "demo", ac.signal, n => { if (n > 0) ac.abort(); });
    } catch (error) { cancelled = error.name === "AbortError"; }
    const afterAbort = await names();
    const { file, release } = await folderArchive(folder, "demo", new AbortController().signal, () => {});
    const header = new TextDecoder().decode(await file.slice(0, 2).arrayBuffer());
    const result = [cancelled, afterAbort.length, (await names()).length, header, file.name, file.size > size];
    await release();
    return [...result, (await names()).length];
  });
  assert.deepEqual(spool, [true, 0, 1, "PK", "demo.zip", true, 0]);
  const touchLocal = touch.getByRole("region", { name: "Local" });
  await touchLocal.getByText("Browse…").waitFor();
  for (const width of [320, 640]) {
    await touch.setViewportSize({ width, height: 600 });
    const { fits, aligned } = await touch.getByRole("region").evaluateAll(([local, remote]) => {
      const heading = local.firstElementChild;
      const bounds = heading.getBoundingClientRect();
      const buttons = Array.from(heading.querySelectorAll("button"));
      return {
        fits: buttons.length === 5 && buttons.every((button) => {
          const rect = button.getBoundingClientRect();
          return rect.width >= 40 && rect.height >= 40 && rect.left >= bounds.left && rect.right <= bounds.right &&
            rect.top >= bounds.top && rect.bottom <= bounds.bottom;
        }),
        aligned: bounds.bottom === remote.firstElementChild.getBoundingClientRect().bottom,
      };
    });
    assert.ok(fits, `Touch actions fit the local heading at ${width}px`);
    if (width === 640) assert.ok(aligned, "Side-by-side headings align after wrapping");
  }
  await touchLocal.getByRole("button", { name: "Downloads", exact: true }).tap();
  await touchLocal.getByText("/home/demo/Downloads").waitFor();
  await touchLocal.getByRole("button", { name: "Home", exact: true }).press("Enter");
  await touchLocal.getByText("/home/demo", { exact: true }).waitFor();
  await touch.evaluate(() => {
    window.rejectSend = true;
    fs.handleRenameEntry(fs.fsEntries[0], "renamed.txt");
  });
  await touch.getByRole("alert").filter({ hasText: "Connection interrupted" }).waitFor();
  await touch.evaluate(() => {
    window.rejectSend = false;
    fs.receive({ type: "fs.rename.res", ok: false, error: "Permission denied" });
  });
  await touch.getByRole("alert").filter({ hasText: "Permission denied" }).waitFor();
  await touch.evaluate(() => fs.receive({ type: "fs.rename.res", ok: true }));
  await touch.getByRole("status").filter({ hasText: "Remote file operation succeeded" }).waitFor();
  assert.equal(await touch.getByRole("alert").count(), 0);
  await touch.close();

  const page = await openManager();
  const local = page.getByRole("region", { name: "Local" });
  const remote = page.getByRole("region", { name: "Remote" });
  const up = local.getByRole("button", { name: "Up", exact: true });
  await local.getByText("/home/demo", { exact: true }).waitFor();
  await local.getByRole("button", { name: "Downloads", exact: true }).click();
  await local.getByText("/home/demo/Downloads").waitFor();
  await local.getByText("Documents", { exact: true }).click();
  await local.getByText("/home/demo/Downloads/Documents").waitFor();
  await up.click();
  await local.getByText("/home/demo/Downloads").waitFor();
  await up.click();
  await local.getByText("/home/demo", { exact: true }).waitFor();
  await up.click();
  await local.getByText("/home", { exact: true }).waitFor();
  await up.click();
  await local.getByText("/", { exact: true }).waitFor();
  assert.ok(await up.isDisabled());
  const editPath = async (pane, path, key = "Enter") => {
    await pane.getByRole("button", { name: /Edit path/ }).click();
    const input = pane.getByRole("textbox", { name: /Edit path/ });
    await input.fill(path);
    await input.press(key);
  };
  await editPath(local, "/discard", "Escape");
  await local.getByText("/", { exact: true }).waitFor();
  await editPath(local, "/some folder");
  await local.getByText("/some folder").waitFor();
  await editPath(local, "/missing");
  await local.getByText("/some folder").waitFor();
  await page.evaluate(() => (window.testDrives = true));
  await editPath(local, "/");
  await local.getByText("C:/").waitFor();
  assert.ok(await remote.getByText("Download", { exact: true }).isDisabled());
  await local.getByText("C:/").click();
  await local.getByText("local.txt").waitFor();
  assert.ok(await remote.getByText("Download", { exact: true }).isEnabled());
  await editPath(remote, "D:/discard", "Escape");
  assert.equal(await page.evaluate(() => sent.length), 0);
  await editPath(remote, "D:/games");
  assert.deepEqual(await page.evaluate(() => sent.pop()), { type: "fs.list", path: "D:/games" });
  await page.evaluate(() => fs.receive({ type: "fs.list.res", error: "Access denied " + "X".repeat(400) }));
  const listError = remote.getByRole("alert").filter({ hasText: "Access denied" });
  assert.ok(await listError.evaluate(el => el.scrollWidth <= el.clientWidth));
  await page.evaluate(() => fs.receive({ type: "fs.list.res", path: "D:/work", entries: fs.fsEntries }));
  await listError.waitFor({ state: "hidden" });
  await local.getByText("Browse…").click();
  await local.getByText("local.txt").click();
  await remote.getByText("remote.txt").click();
  assert.equal(await page.evaluate(() => fs.queue.tasks.length), 0);
  await local.getByText("local.txt").dblclick();
  await remote.getByText("remote.txt").dblclick();
  await page.waitForFunction(() => fs.queue.tasks.length === 2);
  assert.deepEqual(await page.evaluate(() => fs.queue.tasks.map((t) => t.name)), ["local.txt", "remote.txt"]);
  await page.reload();
  await page.addScriptTag({ content: fixture.outputFiles[0].text });
  await local.getByText("Browse…").click();
  await local.getByText("local.txt").dragTo(remote);
  await page.waitForFunction(() => sent.some((p) => p.type === "file.chunk"));
  await page.evaluate(() => {
    const start = sent.find((p) => p.type === "file.start");
    if (start.dir !== "D:/work" || new TextDecoder().decode(sent[1].bytes) !== "local") throw Error("wrong upload");
    fs.receive({ type: "file.ack", id: start.id, ok: true });
    fs.receive({ type: "fs.list.res", path: fs.fsPath, entries: fs.fsEntries });
  });
  const newFolder = local.getByRole("button", { name: "New folder" });
  await newFolder.click();
  await local.getByRole("textbox", { name: "Enter folder name…" }).press("Escape");
  assert.equal(await local.getByRole("textbox").count(), 0);
  assert.ok(await newFolder.evaluate(el => document.activeElement === el));
  const documentsRow = local.getByRole("group", { name: "Documents", exact: true });
  const localFileRow = local.getByRole("group", { name: "local.txt", exact: true });
  await documentsRow.focus();
  await page.keyboard.press("ArrowDown");
  assert.ok(await localFileRow.evaluate(el => document.activeElement === el));
  assert.equal(await documentsRow.getAttribute("tabindex"), "-1");
  await page.keyboard.press("F2");
  const rename = local.getByRole("textbox", { name: "Rename" });
  assert.equal(await rename.inputValue(), "local.txt");
  await rename.press("Escape");
  assert.ok(await localFileRow.evaluate(el => document.activeElement === el));
  await page.keyboard.press("ArrowUp");
  assert.ok(await documentsRow.evaluate(el => document.activeElement === el));
  await local.getByText("ZIP").click();
  await page.waitForFunction(() => sent.some((p) => p.name === "Documents.zip"));
  await page.evaluate(() => {
    const { id } = sent.find((p) => p.name === "Documents.zip");
    if (!new TextDecoder().decode(sent.find((p) => p.type === "file.chunk" && p.id === id).bytes).startsWith("PK"))
      throw Error("invalid ZIP");
    fs.receive({ type: "file.ack", id, ok: true });
    fs.receive({ type: "fs.list.res", path: fs.fsPath, entries: fs.fsEntries });
  });
  await remote.getByText("remote.txt").dragTo(local);
  await page.waitForFunction(() => sent.some((p) => p.type === "fs.get"));
  await local.getByRole("button", { name: "Downloads", exact: true }).click();
  await local.getByText("/home/demo/Downloads").waitFor();
  await page.evaluate(() => {
    const { id } = sent.find((p) => p.type === "fs.get");
    simulateDownload(id, "remote");
  });
  await page.waitForFunction(() => writes.length === 3);
  assert.deepEqual(await page.evaluate(() => writes), [{ id: 8, parts: [], name: "remote.txt" }, "remote", true]);
  await page.evaluate(async () => {
    window.forceJSONFileWrite = true;
    try {
      await window.writeTestDownload(true, "compatibility.txt", new AbortController().signal);
    } finally {
      window.forceJSONFileWrite = false;
    }
  });
  assert.deepEqual(await page.evaluate(() => writes.slice(3)), [{ id: 7, parts: [], name: "compatibility.txt" }, "\x01", true]);
  assert.deepEqual(await page.evaluate(async () => {
    const prior = writes.length;
    writeOffsets.length = 0;
    const block = 384 * 1024;
    await window.writeTestDownload(true, "blocks.txt", new AbortController().signal, new Uint8Array(block + 17).fill(65));
    return [writeOffsets, writes.slice(prior + 1, -1).map((part) => part.length), writes.at(-1)];
  }), [[0, 384 * 1024], [384 * 1024, 17], true]);
  await remote.getByText("ZIP").click();
  assert.equal(await page.evaluate(() => fs.queue.tasks.at(-1).name), "Archive.zip");
  await page.evaluate(() => {
    window.__prevEntries = fs.fsEntries;
    const longName = "NTUSER.DAT{ace191ac-3fb4-11f0-ad5f-f0d41537cbe3}.TMContainer00000000000000000001.regtrans-ms";
    fs.receive({
      type: "fs.list.res",
      path: fs.fsPath,
      entries: [
        ...fs.fsEntries,
        { name: longName, path: "D:/work/" + longName, size: 524288, is_dir: false },
      ],
    });
  });
  for (const width of [960, 640, 360]) {
    await page.setViewportSize({ width, height: 600 });
    for (const pane of [local, remote]) {
      assert.ok(
        await pane.evaluate((el) => el.scrollWidth <= el.clientWidth && el.getBoundingClientRect().right <= innerWidth),
        String(width),
      );
    }
    const gridOverflow = await local.evaluate((el) => {
      const grid = el.parentElement;
      return grid.scrollWidth > grid.clientWidth;
    });
    assert.ok(!gridOverflow, `Dual-pane grid must not overflow horizontally at ${width}px`);
    if (width >= 640) {
      const { headingGap, widthDiff } = await page.getByRole("region").evaluateAll(([l, r]) => ({
        headingGap: Math.abs(r.firstElementChild.getBoundingClientRect().right - r.getBoundingClientRect().right),
        widthDiff: Math.abs(l.getBoundingClientRect().width - r.getBoundingClientRect().width),
      }));
      assert.ok(headingGap <= 1, `Remote heading gap ${headingGap}px at ${width}px`);
      assert.ok(widthDiff <= 2, `Pane width diff ${widthDiff}px at ${width}px`);
    }
  }
  await page.setViewportSize({ width: 960, height: 600 });
  await page.evaluate(() => {
    const entries = Array.from({ length: 5000 }, (_, i) => {
      const name = String(i).padStart(5, "0") + ".txt";
      return { name, path: fs.fsPath + "/" + name, size: 10, is_dir: false };
    });
    fs.receive({ type: "fs.list.res", path: fs.fsPath, entries });
  });
  const first = remote.getByRole("group", { name: "00000.txt" });
  await first.focus();
  assert.ok(await remote.locator("[data-file-row]").count() < 60);
  await page.keyboard.press("End");
  await page.waitForFunction(() => document.activeElement?.getAttribute("aria-label") === "04999.txt");
  await page.keyboard.press("F2");
  const lastEditor = remote.getByRole("textbox", { name: "Rename" });
  assert.equal(await lastEditor.inputValue(), "04999.txt");
  await lastEditor.press("Escape");
  await page.keyboard.press("Home");
  await page.waitForFunction(() => document.activeElement?.getAttribute("aria-label") === "00000.txt");
  assert.ok(await remote.locator("[data-file-row]").count() < 60);
  await page.evaluate(() => {
    fs.receive({ type: "fs.list.res", path: fs.fsPath, entries: window.__prevEntries });
  });
  await page.evaluate(() => {
    fs.queue.reset();
    fs.receive({ type: "fs.list.res", path: "/", entries: [] });
  });
  await remote.getByText("Upload here").waitFor();
  assert.ok(await remote.getByRole("button", { name: "Upload here" }).isDisabled());
  const expected = Buffer.from(Uint8Array.from({ length: 384 * 1024 + 32768 + 17 }, (_, i) => (i * 31 + Math.floor(i / 1024)) % 256));
  const verifyUpload = async (name) => {
    await page.waitForFunction(name => sent.some(packet => packet.type === "file.probe" && packet.name === name) ||
      fs.queue.tasks.some(task => task.name === name && task.state === "failed"), name);
    const { probe, error } = await page.evaluate(name => ({
      probe: sent.find(packet => packet.type === "file.probe" && packet.name === name),
      error: fs.queue.tasks.find(task => task.name === name)?.error,
    }), name);
    assert.ok(probe, error);
    await page.evaluate(id => fs.receive({type: "file.probe.res", id, offset: 0}), probe.id);
    await page.waitForFunction(id => fs.queue.tasks.some(task => task.id === id && task.state === "confirming"), probe.id);
    const received = await page.evaluate(id => sent.filter(packet => packet.type === "file.chunk" && packet.id === id).map(packet => Array.from(packet.bytes)), probe.id);
    assert.deepEqual(Buffer.concat(received.map(chunk => Buffer.from(chunk))), expected);
    await page.evaluate(id => {
      fs.receive({type: "file.ack", id, ok: true});
      fs.receive({type: "fs.list.res", path: "D:/work", entries: fs.fsEntries});
    }, probe.id);
  };
  for (const responseType of ["array", "binary"]) {
    await page.evaluate(type => {
      window.testNativeReads = type;
      window.sent.length = 0;
      fs.receive({ type: "fs.list.res", path: "D:/work", entries: fs.fsEntries });
    }, responseType);
    await local.getByRole("button", { name: "Downloads", exact: true }).click();
    await local.getByText("XDesk-test.dmg").dblclick();
    await verifyUpload("XDesk-test.dmg");
  }
  // Use Chromium's real origin-private filesystem for the directory handle API.
  await page.goto("http://localhost/?web");
  await page.evaluate(async () => {
    const root = await navigator.storage.getDirectory();
    const dir = await root.getDirectoryHandle("Test", { create: true });
    const file = await dir.getFileHandle("remote.txt", { create: true });
    const writer = await file.createWritable();
    await writer.write("original");
    await writer.close();
    window.showDirectoryPicker = async () => dir;
  });
  await page.addScriptTag({ content: fixture.outputFiles[0].text });
  await local.getByText("Choose local folder").click();
  await page.evaluate(async () => {
    const controller = new AbortController();
    const original = FileSystemFileHandle.prototype.createWritable;
    FileSystemFileHandle.prototype.createWritable = async function (...args) {
      const stream = await original.apply(this, args);
      controller.abort();
      return stream;
    };
    try {
      await window.writeTestDownload(false, "cancelled.txt", controller.signal);
      throw new Error("Expected cancellation");
    } catch (error) {
      if (error.name !== "AbortError") throw error;
    } finally {
      FileSystemFileHandle.prototype.createWritable = original;
    }
    const dir = await window.showDirectoryPicker();
    for await (const name of dir.keys()) {
      if (name === "cancelled.txt") throw new Error("Cancellation left an empty file");
    }
  });
  await local.getByText("remote.txt").waitFor();
  await remote.getByText("Download", { exact: true }).click();
  await page.evaluate(() => {
    const { id } = sent.find((p) => p.type === "fs.get");
    simulateDownload(id, "new");
  });
  await local.getByText("remote (1).txt").waitFor();
  assert.deepEqual(
    await page.evaluate(async () => {
      const dir = await window.showDirectoryPicker();
      return Promise.all(
        ["remote.txt", "remote (1).txt"].map(async (name) => (await (await dir.getFileHandle(name)).getFile()).text()),
      );
    }),
    ["original", "new"],
  );
  await local.getByText("remote.txt", { exact: true }).dragTo(remote);
  await page.waitForFunction(() => sent.some((p) => p.type === "file.chunk" && new TextDecoder().decode(p.bytes) === "original"));
  await page.evaluate(() => {
    fs.queue.reset();
    window.sent.length = 0;
    fs.receive({type: "fs.list.res", path: "D:/work", entries: fs.fsEntries});
  });
  await remote.locator('input[type="file"]').setInputFiles({
    name: "browser-test.dmg", mimeType: "application/octet-stream", buffer: expected,
  });
  await verifyUpload("browser-test.dmg");
  console.log("Verified multi-block DMG uploads through native array, native binary and browser file inputs");
  console.log("Verified both drag directions, pinned download folder, ZIP, Windows drive list and narrow panes");
} finally {
  await browser.close();
}
