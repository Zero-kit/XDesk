import { invokeTauriStrict as invoke, isTauriRuntime } from "./platform.ts";
import { FILE_READ_BYTES as block, type UploadFile } from "./transfers.ts";

export interface LocalItem {
  name: string;
  size: number;
  is_dir: boolean;
  file?: File;
}

export interface LocalFolder {
  path: string;
  action?(action: "mkdir" | "delete" | "rename" | "reveal", name: string, newName?: string): Promise<void>;
  list(): Promise<LocalItem[]>;
  child(name: string): Promise<LocalFolder>;
  file(item: LocalItem): Promise<UploadFile>;
  save(name: string, data: Blob, signal: AbortSignal): Promise<void>;
}

function nativeFolder(id: number, root: string, parts: string[]): LocalFolder {
  const args = { id, parts };
  const sep = root.includes("\\") ? "\\" : "/";
  return {
    path: parts.length ? root.replace(/[\\/]$/, "") + sep + parts.join(sep) : root,
    action: (action, name, newName) => invoke("local_action", { ...args, action, name, newName }),
    list: () => invoke("local_entries", args),
    child: async (name) => nativeFolder(id, root, [...parts, name]),
    async file({ name, size }) {
      // Read several transport packets per IPC call without loading the whole file.
      let offset = -1;
      let buffer: ArrayBuffer;
      return {
        name,
        size,
        slice(start, end) {
          return {
            async arrayBuffer() {
              if (start === 0 || offset < 0 || start < offset || end > offset + buffer.byteLength) {
                buffer = await invoke("local_read", { id, parts: [...parts, name], offset: start });
                offset = start;
              }
              return buffer.slice(start - offset, end - offset);
            },
          };
        },
      };
    },
    async save(name, data, signal) {
      const key = await invoke<string>("local_begin", { ...args, name });
      let commit = false;
      try {
        for (let offset = 0; offset < data.size; offset += block) {
          signal.throwIfAborted();
          const bytes = new Uint8Array(await data.slice(offset, offset + block).arrayBuffer());
          let binary = "";
          for (let i = 0; i < bytes.length; i += 8192) binary += String.fromCharCode(...bytes.subarray(i, i + 8192));
          await invoke("local_append", { id, key, data: btoa(binary) });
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
    const picked = await invoke<[number, string] | null>("choose_local_folder");
    return picked ? nativeFolder(picked[0], picked[1], []) : undefined;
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
    async save(name, data, signal) {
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
          await stream.write(data);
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
