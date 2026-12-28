import { invokeTauriStrict as invoke, isTauriRuntime } from "./platform.ts";
import type { UploadFile } from "./transfers.ts";
import { LOCAL_FILE_BLOCK_BYTES as block } from "./product.ts";

function encodeLocalBlock(data: Uint8Array): string {
  let binary = "";
  for (let offset = 0; offset < data.length; offset += 8192) {
    binary += String.fromCharCode(...data.subarray(offset, offset + 8192));
  }
  return btoa(binary);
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
  list(): Promise<LocalItem[]>;
  child(name: string): Promise<LocalFolder>;
  file(item: LocalItem): Promise<UploadFile>;
  save(name: string, chunks: readonly Uint8Array[], signal: AbortSignal): Promise<void>;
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

function nativeFolder(info: FolderInfo, parts: string[] = []): LocalFolder {
  const { id, path: root } = info;
  let first = !parts.length;
  const args = { id, parts };
  const sep = root.includes("\\") ? "\\" : "/";
  return {
    path: parts.length ? root.replace(/[\\/]$/, "") + sep + parts.join(sep) : root,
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
      let commit = false;
      try {
        const buffer = new Uint8Array(block);
        let filled = 0;
        for (const chunk of chunks) {
          for (let offset = 0; offset < chunk.length;) {
            signal.throwIfAborted();
            const count = Math.min(buffer.length - filled, chunk.length - offset);
            buffer.set(chunk.subarray(offset, offset + count), filled);
            filled += count;
            offset += count;
            if (filled === buffer.length) {
              await invoke("local_append", { id, key, data: encodeLocalBlock(buffer) });
              filled = 0;
            }
          }
        }
        if (filled) {
          signal.throwIfAborted();
          await invoke("local_append", { id, key, data: encodeLocalBlock(buffer.subarray(0, filled)) });
        }
        signal.throwIfAborted();
        commit = true;
      } finally {
        await invoke("local_finish", { id, key, commit });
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
    async list() {
      const items: LocalItem[] = [];
      for await (const handle of (
        dir as FileSystemDirectoryHandle & { values(): AsyncIterable<FileSystemHandle> }
      ).values()) {
        const is_dir = handle.kind === "directory";
        const size = is_dir ? 0 : (await (handle as FileSystemFileHandle).getFile()).size;
        items.push({ name: handle.name, size, is_dir });
      }
      return items;
    },
    async child(name) {
      return browserFolder(await dir.getDirectoryHandle(name), path + "/" + name);
    },
    async file(item) {
      return (await dir.getFileHandle(item.name)).getFile();
    },
    async save(name, chunks, signal) {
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
        const handle = await dir.getFileHandle(candidate, { create: true });
        const stream = await handle.createWritable();
        try {
          signal.throwIfAborted();
          for (const chunk of chunks) {
            signal.throwIfAborted();
            await stream.write(chunk as BufferSource);
          }
          signal.throwIfAborted();
          await stream.close();
        } catch (err) {
          await stream.abort().catch(() => {});
          throw err;
        }
        return;
      }
      throw Error();
    },
  };
}
