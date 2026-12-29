import { Zip, ZipPassThrough } from "fflate";
import { FILE_READ_BYTES, type UploadFile } from "./transfers.ts";
import { ArchiveError, type LocalFolder, type LocalItem } from "./localFiles";
import { MAX_TRANSFER_FILE_BYTES } from "./fileProtocol.ts";

type Entry = { path: string; dir?: LocalFolder; item?: LocalItem };
const valid = (name: string) => name && !/[\\/\0]/.test(name) && !/^\.{1,2}$/.test(name);

// Collect metadata before reading file contents. Stored ZIP entries have a
// local header, data descriptor and central directory record.
async function scan(root: LocalFolder, name: string, signal: AbortSignal) {
  if (!valid(name)) throw new ArchiveError("archiveInvalid");
  const files: Entry[] = [];
  const encoder = new TextEncoder();
  let estimate = 22, count = 0;
  function add(entry: Entry) {
    const length = encoder.encode(entry.path).length;
    if (length > 65535) throw new ArchiveError("archiveInvalid");
    estimate += 92 + 2 * length + (entry.item?.size ?? 0);
    if (estimate > MAX_TRANSFER_FILE_BYTES) throw new ArchiveError("archiveTooLarge");
    files.push(entry);
  }
  const ancestors = new Set<LocalFolder>();
  async function visit(dir: LocalFolder, prefix: string) {
    signal.throwIfAborted();
    if (ancestors.size >= 64 || ancestors.has(dir)) throw new ArchiveError("archiveInvalid");
    ancestors.add(dir);
    const entries = await dir.list(signal);
    signal.throwIfAborted();
    if (!entries.length) add({ path: prefix });
    for (const item of entries) {
      signal.throwIfAborted();
      if (++count >= 65535 || !valid(item.name) || !Number.isSafeInteger(item.size) || item.size < 0)
        throw new ArchiveError("archiveInvalid");
      const path = prefix + item.name;
      if (item.is_dir) await visit(await dir.child(item.name), path + "/");
      else add({ dir, item, path });
    }
    ancestors.delete(dir);
  }
  await visit(root, name + "/");
  return { files, estimate };
}

// The transfer queue owns the snapshot until completion, removal or disposal.
// A failed transfer can still retry and seek into the same ZIP.
async function temporaryArchive(signal: AbortSignal) {
  if (!navigator.storage?.getDirectory || !crypto.randomUUID) return;
  const root = await navigator.storage.getDirectory().catch(() => undefined);
  if (!root) return;
  signal.throwIfAborted();
  const key = "xdesk-upload-" + crypto.randomUUID();
  const remove = () => root.removeEntry(key).catch(() => {});
  const handle = await root.getFileHandle(key, { create: true });
  try {
    if (!handle.createWritable) {
      await remove();
      return;
    }
    const writer = await handle.createWritable();
    return { writer, handle, remove };
  } catch (error) {
    await remove();
    throw error;
  }
}

export async function folderArchive(folder: LocalFolder, name: string, signal: AbortSignal,
  progress: (percent: number, estimate: number) => void): Promise<{ file: UploadFile; release?: () => void }> {
  const { files, estimate } = await scan(folder, name, signal);
  signal.throwIfAborted();
  progress(0, estimate);
  const temp = estimate >= 8 * 1024 ** 2 ? await temporaryArchive(signal) : undefined;
  const parts: Uint8Array<ArrayBuffer>[] = [];
  let bytes = 0, last = 0;
  const zip = new Zip((error, chunk) => {
    if (error) throw error;
    bytes += chunk.length;
    if (bytes > MAX_TRANSFER_FILE_BYTES) throw new ArchiveError("archiveTooLarge");
    if (chunk.length) parts.push(chunk as Uint8Array<ArrayBuffer>);
  });
  async function flush() {
    signal.throwIfAborted();
    if (temp && parts.length) {
      await temp.writer.write(new Blob(parts));
      parts.length = 0;
      signal.throwIfAborted();
    }
    const percent = Math.min(99, Math.floor(100 * bytes / estimate));
    if (percent > last) {
      last = percent;
      progress(percent, estimate);
    }
  }
  try {
    for (const { path, dir, item } of files) {
      signal.throwIfAborted();
      const entry = new ZipPassThrough(path);
      zip.add(entry);
      if (dir && item) {
        const file = await dir.file(item);
        if (file.size !== item.size) throw new ArchiveError("archiveChanged");
        for (let offset = 0; offset < file.size; offset += FILE_READ_BYTES) {
          signal.throwIfAborted();
          const end = Math.min(file.size, offset + FILE_READ_BYTES);
          const data = new Uint8Array(await file.slice(offset, end).arrayBuffer());
          signal.throwIfAborted();
          if (data.length !== end - offset) throw new ArchiveError("archiveChanged");
          entry.push(data);
          await flush();
        }
      }
      entry.push(new Uint8Array(), true);
      if (parts.length >= 128) await flush();
    }
    zip.end();
    await flush();
    if (!temp) return { file: new File(parts, name + ".zip", { type: "application/zip" }) };
    await temp.writer.close();
    const snapshot = await temp.handle.getFile();
    signal.throwIfAborted();
    if (snapshot.size !== bytes) throw new ArchiveError("archiveStorage");
    return {
      file: { name: name + ".zip", size: bytes, slice: (start, end) => snapshot.slice(start, end) },
      release: temp.remove,
    };
  } catch (error) {
    if (temp) {
      await temp.writer.abort().catch(() => {});
      await temp.remove();
    }
    throw error;
  }
}
