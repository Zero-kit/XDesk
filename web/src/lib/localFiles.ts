import { invokeTauriStrict as invoke, isTauriRuntime } from "./platform.ts";
import type { UploadFile } from "./transfers.ts";
import { downloadChunks, type DownloadData } from "./downloadStore.ts";
import { LOCAL_FILE_BLOCK_BYTES as block } from "./product.ts";
import { encodeBase64 } from "./base64.ts";

export class ArchiveError extends Error {
  constructor(readonly key: "archiveTooLarge" | "archiveInvalid" | "archiveChanged" | "archiveStorage") {
    super(key);
  }
}

export interface LocalItem {
  name: string;
  size: number;
  is_dir: boolean;
  file?: File;
}

export interface LocalFolder {
  path: string;
  parent?: string;
  drives?: boolean;
  action?(action: "mkdir" | "delete" | "rename" | "reveal", name: string, newName?: string): Promise<void>;
  pin?(): Promise<{ folder: LocalFolder; release: () => void }>;
  list(signal?: AbortSignal): Promise<LocalItem[]>;
  child(name: string): Promise<LocalFolder>;
  file(item: LocalItem): Promise<UploadFile>;
  save(name: string, chunks: DownloadData, signal: AbortSignal): Promise<void>;
}

interface FolderInfo {
  id: number;
  path: string;
  parent: string;
  entries: LocalItem[];
}

export async function browseFolder(target: string): Promise<LocalFolder> {
  return nativeFolder(await invoke<FolderInfo>("local_browse", { target }));
}

export function joinLocalPath(root: string, ...parts: string[]): string {
  if (!parts.length) return root;
  const windows = /^[a-z]:[\\/]|^\\\\/i.test(root);
  const separator = windows && root.lastIndexOf("\\") >= root.lastIndexOf("/") ? "\\" : "/";
  const base = root.endsWith(separator) ? root : root + separator;
  return base + parts.join(separator);
}

function nativeFolder(info: FolderInfo, parts: string[] = []): LocalFolder {
  const { id, path: root } = info;
  let first = !parts.length;
  const args = { id, parts };
  return {
    path: joinLocalPath(root, ...parts),
    parent: !parts.length ? info.parent : undefined,
    drives: id === 0,
    pin: id === 0 ? undefined : async () => {
      const pinnedId = await invoke<number>("local_pin", args);
      return {
        folder: nativeFolder({ id: pinnedId, path: root, parent: "", entries: [] }),
        release: () => { void invoke("local_unpin", { id: pinnedId }).catch(() => {}); },
      };
    },
    action:
      id === 0 ? undefined : (action, name, newName) => invoke("local_action", { ...args, action, name, newName }),
    async list() {
      if (first) {
        first = false;
        return info.entries;
      }
      return id === 0
        ? (await invoke<FolderInfo>("local_browse", { target: "/" })).entries
        : invoke<LocalItem[]>("local_entries", args);
    },
    child: async (name) => nativeFolder(info, [...parts, name]),
    async file({ name, size }) {
      // A cached IPC block may cover multiple transport chunks. A caller
      // can also request a larger range without changing the native limit.
      let offset = -1;
      let buffer = new Uint8Array(0);
      return {
        name,
        size,
        slice(start, end) {
          return {
            async arrayBuffer() {
              const length = Math.max(0, Math.min(size, end) - start);
              const data = new Uint8Array(length);
              let copied = 0;
              while (copied < length) {
                const position = start + copied;
                if (position === 0 || position < offset || position >= offset + buffer.byteLength) {
                  // Tauri postMessage may return raw bytes as a JSON array.
                  const result = await invoke<ArrayBuffer | number[]>("local_read", {
                    id, parts: [...parts, name], offset: position,
                  });
                  buffer = Array.isArray(result) ? Uint8Array.from(result) : new Uint8Array(result);
                  offset = position;
                  if (!buffer.byteLength) break;
                }
                const from = position - offset;
                const count = Math.min(length - copied, buffer.byteLength - from);
                data.set(buffer.subarray(from, from + count), copied);
                copied += count;
              }
              return copied === length ? data.buffer : data.buffer.slice(0, copied);
            },
          };
        },
      };
    },
    async save(name, chunks, signal) {
      const key = await invoke<string>("local_begin", { ...args, name });
      let binary = true;
      let offset = 0;
      const append = async (bytes: Uint8Array) => {
        signal.throwIfAborted();
        if (binary) {
          binary = (await invoke<boolean>("local_append", bytes, { headers: {
            "x-xdesk-file-grant": String(id), "x-xdesk-file-key": key, "x-xdesk-file-offset": String(offset),
          } })) !== false;
        }
        if (!binary) {
          signal.throwIfAborted();
          await invoke("local_append", { id, key, offset, data: encodeBase64(bytes) });
        }
        offset += bytes.length;
      };
      let commit = false;
      try {
        const buffer = new Uint8Array(block);
        let filled = 0;
        for await (const chunk of downloadChunks(chunks, signal)) {
          for (let offset = 0; offset < chunk.length;) {
            signal.throwIfAborted();
            const count = Math.min(buffer.length - filled, chunk.length - offset);
            buffer.set(chunk.subarray(offset, offset + count), filled);
            filled += count;
            offset += count;
            if (filled === buffer.length) {
              await append(buffer);
              filled = 0;
            }
          }
        }
        if (filled) {
          signal.throwIfAborted();
          await append(buffer.subarray(0, filled));
        }
        signal.throwIfAborted();
        commit = true;
      } finally {
        if (commit) await invoke("local_finish", { id, key, commit });
        else await invoke("local_finish", { id, key, commit }).catch(() => {});
      }
    },
  };
}

type DirectoryPicker = (options: { mode: "readwrite" }) => Promise<FileSystemDirectoryHandle>;
function picker() {
  if (typeof window === "undefined") return undefined;
  return (window as Window & { showDirectoryPicker?: DirectoryPicker }).showDirectoryPicker;
}

export function canChooseFolder() {
  return isTauriRuntime() || !!picker();
}

export async function chooseFolder(): Promise<LocalFolder | undefined> {
  if (isTauriRuntime()) {
    const picked = await invoke<FolderInfo | null>("choose_local_folder");
    return picked ? nativeFolder(picked) : undefined;
  }
  const dir = await picker()?.call(window, { mode: "readwrite" });
  return dir && browserFolder(dir, dir.name);
}

function browserFolder(dir: FileSystemDirectoryHandle, path: string): LocalFolder {
  return {
    path,
    async list(signal) {
      const items: LocalItem[] = [];
      for await (const handle of (
        dir as FileSystemDirectoryHandle & { values(): AsyncIterable<FileSystemHandle> }
      ).values()) {
        signal?.throwIfAborted();
        const is_dir = handle.kind === "directory";
        const size = is_dir ? 0 : (await (handle as FileSystemFileHandle).getFile()).size;
        items.push({ name: handle.name, size, is_dir });
      }
      return items;
    },
    async child(name) {
      return browserFolder(await dir.getDirectoryHandle(name), joinLocalPath(path, name));
    },
    async file(item) {
      return (await dir.getFileHandle(item.name)).getFile();
    },
    async save(name, chunks, signal) {
      const write = () => saveBrowserDownload(dir, name, chunks, signal);
      if (navigator.locks) await navigator.locks.request("xdesk-local-download", { signal }, write);
      else await write();
    },
  };
}

async function saveBrowserDownload(dir: FileSystemDirectoryHandle, name: string, chunks: DownloadData, signal: AbortSignal) {
  if (!name || name === "." || name === ".." || /[\\/]/.test(name)) throw Error();
  const dot = name.lastIndexOf(".");
  const stem = dot > 0 ? name.slice(0, dot) : name;
  const ext = name.slice(stem.length);
  for (let i = 0; i < 10000; i++) {
    signal.throwIfAborted();
    const candidate = i ? stem + " (" + i + ")" + ext : name;
    try {
      await dir.getFileHandle(candidate);
      continue;
    } catch (err) {
      if (!(err instanceof DOMException)) throw err;
      if (err.name === "TypeMismatchError") continue;
      if (err.name !== "NotFoundError") throw err;
    }
    signal.throwIfAborted();
    const handle = await dir.getFileHandle(candidate, { create: true });
    let stream: FileSystemWritableFileStream | undefined;
    try {
      signal.throwIfAborted();
      stream = await handle.createWritable();
      for await (const chunk of downloadChunks(chunks, signal)) {
        signal.throwIfAborted();
        await stream.write(chunk as BufferSource);
      }
      signal.throwIfAborted();
      await stream.close();
    } catch (err) {
      await stream?.abort().catch(() => {});
      try {
        const entry = await dir.getFileHandle(candidate);
        if (await handle.isSameEntry(entry) && (await entry.getFile()).size === 0) await dir.removeEntry(candidate);
      } catch { /* Preserve the write error if the placeholder could not be removed. */ }
      throw err;
    }
    return;
  }
  throw Error();
}
