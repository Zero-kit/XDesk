type Access = {
  write(data: Uint8Array, options: { at: number }): number;
  flush(): void;
  close(): void;
};
type SyncFile = FileSystemFileHandle & { createSyncAccessHandle?: () => Promise<Access> };
export type DownloadStoreMessage =
  | { type: "open"; file: FileSystemFileHandle }
  | { type: "write"; entries: { at: number; data: Uint8Array }[] }
  | { type: "close" };

let access: Access | undefined;

self.onmessage = async ({ data }: MessageEvent<DownloadStoreMessage>) => {
  try {
    if (data.type === "open") {
      const file: SyncFile = data.file;
      if (!file.createSyncAccessHandle) throw Error("OPFS sync handle unavailable");
      access = await file.createSyncAccessHandle();
    } else if (data.type === "write") {
      if (!access) throw Error("OPFS handle closed");
      for (const entry of data.entries) {
        if (access.write(entry.data, { at: entry.at }) !== entry.data.byteLength) throw Error("Short OPFS write");
      }
      // The owner can release these buffers only after the whole batch is readable.
      access.flush();
    } else if (access) {
      access.close();
      access = undefined;
    }
    self.postMessage(true);
  } catch {
    self.postMessage(false);
  }
};
