import { Zip, ZipPassThrough } from "fflate";
import { FILE_READ_BYTES } from "./transfers";
import type { LocalFolder } from "./localFiles";
import { MAX_TRANSFER_FILE_BYTES } from "./fileProtocol";

// Stream each input into the ZIP so only the resulting archive stays in memory.
export async function folderArchive(folder: LocalFolder, name: string) {
  const parts: BlobPart[] = [];
  let bytes = 0;
  let count = 0;
  const zip = new Zip((error, chunk) => {
    if (error) throw error;
    bytes += chunk.length;
    if (bytes > MAX_TRANSFER_FILE_BYTES) throw Error();
    parts.push(chunk as BlobPart);
  });
  const ancestors = new Set<LocalFolder>();
  async function visit(dir: LocalFolder, prefix: string) {
    if (ancestors.size >= 64 || ancestors.has(dir)) throw Error("Folder archive exceeds the supported directory depth");
    ancestors.add(dir);
    const entries = await dir.list();
    if (!entries.length) {
      const empty = new ZipPassThrough(prefix);
      zip.add(empty);
      empty.push(new Uint8Array(), true);
    }
    for (const item of entries) {
      if (++count >= 65535 || !item.name || /[\\/]/.test(item.name) || /^\.{1,2}$/.test(item.name)) throw Error();
      const path = prefix + item.name;
      if (item.is_dir) {
        await visit(await dir.child(item.name), path + "/");
        continue;
      }
      const file = await dir.file(item);
      if (file.size + bytes > MAX_TRANSFER_FILE_BYTES) throw Error();
      const entry = new ZipPassThrough(path);
      zip.add(entry);
      for (let offset = 0; offset < file.size; offset += FILE_READ_BYTES) {
        const end = Math.min(file.size, offset + FILE_READ_BYTES);
        const data = new Uint8Array(await file.slice(offset, end).arrayBuffer());
        if (data.length !== end - offset) throw Error();
        entry.push(data);
      }
      entry.push(new Uint8Array(), true);
    }
    ancestors.delete(dir);
  }
  await visit(folder, name + "/");
  zip.end();
  return new File(parts, name + ".zip", { type: "application/zip" });
}
