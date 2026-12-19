import { useRef, useState } from "react";
import { RemoteFSEntry } from "../components/stream/RemoteFileBrowser";
import { StreamControlPacket } from "../lib/streamControl";

interface DownloadAssembly {
  id: string;
  name: string;
  expected: number;
  received: number;
  chunks: Array<Uint8Array | null>;
}

interface UseRemoteFileBrowserOptions {
  sendCtrl: (jsonText: string) => boolean;
  sendDroppedFile: (file: File, targetDir?: string) => Promise<void>;
  showToast: (msg: string, durationMs?: number) => void;
}

export function useRemoteFileBrowser({
  sendCtrl,
  sendDroppedFile,
  showToast,
}: UseRemoteFileBrowserOptions) {
  const [fsOpen, setFsOpen] = useState(false);
  const [fsPath, setFsPath] = useState("");
  const [fsParent, setFsParent] = useState("");
  const [fsEntries, setFsEntries] = useState<RemoteFSEntry[]>([]);
  const [fsError, setFsError] = useState("");
  const [fsLoading, setFsLoading] = useState(false);
  const fsPathRef = useRef("");
  const fsDownloadRef = useRef<DownloadAssembly | null>(null);

  const requestFSList = (path: string) => {
    setFsLoading(true);
    setFsError("");
    sendCtrl(JSON.stringify({ type: "fs.list", path }));
  };

  const handleOpenFileBrowser = () => {
    setFsOpen(true);
    requestFSList(fsPathRef.current);
  };

  const handleDownloadRemoteFile = (entry: RemoteFSEntry) => {
    const id = `dl_${Date.now().toString(36)}_${Math.random().toString(36).slice(2, 6)}`;
    sendCtrl(JSON.stringify({ type: "fs.get", id, path: entry.path }));
    showToast(
      entry.is_dir
        ? `正在打包并拉取远端文件夹：${entry.name}.zip…`
        : `正在拉取远端文件：${entry.name}…`,
      15000,
    );
  };

  const handleCreateFolder = (name: string) => {
    const trimmed = name.trim();
    if (!trimmed) return;
    const dir = fsPathRef.current;
    if (!dir || dir === "/") {
      showToast("无法在根目录新建文件夹", 3000);
      return;
    }
    sendCtrl(JSON.stringify({ type: "fs.mkdir", dir, name: trimmed }));
  };

  const handleRenameEntry = (entry: RemoteFSEntry, newName: string) => {
    const trimmed = newName.trim();
    if (!trimmed || trimmed === entry.name) return;
    sendCtrl(JSON.stringify({ type: "fs.rename", path: entry.path, new_name: trimmed }));
  };

  const handleDeleteEntry = (entry: RemoteFSEntry) => {
    sendCtrl(JSON.stringify({ type: "fs.delete", path: entry.path }));
  };

  const handleUploadToDir = (files: FileList, dir: string) => {
    void (async () => {
      for (let i = 0; i < files.length; i++) {
        await sendDroppedFile(files[i], dir);
      }
      requestFSList(dir);
    })();
  };

  const handleFSListPacket = (pkt: StreamControlPacket) => {
    setFsLoading(false);
    if (pkt.error) {
      setFsError(pkt.error);
      return;
    }
    const nextPath = pkt.path || "";
    fsPathRef.current = nextPath;
    setFsPath(nextPath);
    setFsParent(pkt.parent || "");
    setFsEntries(Array.isArray(pkt.entries) ? pkt.entries : []);
  };

  const handleFSOpPacket = (pkt: StreamControlPacket) => {
    if (pkt.ok) {
      showToast(pkt.type === "fs.mkdir.res" ? "已新建远端文件夹" : "远端文件操作成功", 2500);
      requestFSList(fsPathRef.current);
    } else {
      showToast(`操作失败：${pkt.error || "未知错误"}`, 3500);
    }
  };

  const handleFSFilePacket = (pkt: StreamControlPacket) => {
    if (pkt.type === "fs.file.ack" && !pkt.ok) {
      fsDownloadRef.current = null;
      showToast(`下载失败：${pkt.error || "未知错误"}`, 3500);
      return;
    }
    if (pkt.type === "fs.file.start" && pkt.id && pkt.name && pkt.chunks) {
      fsDownloadRef.current = {
        id: pkt.id,
        name: pkt.name,
        expected: pkt.chunks,
        received: 0,
        chunks: new Array<Uint8Array | null>(pkt.chunks).fill(null),
      };
      return;
    }
    if (pkt.type === "fs.file.chunk" && pkt.id && typeof pkt.index === "number" && pkt.data) {
      const asm = fsDownloadRef.current;
      if (!asm || asm.id !== pkt.id || pkt.index < 0 || pkt.index >= asm.expected) return;
      const bin = atob(pkt.data);
      const bytes = new Uint8Array(bin.length);
      for (let i = 0; i < bin.length; i++) bytes[i] = bin.charCodeAt(i);
      if (!asm.chunks[pkt.index]) asm.received++;
      asm.chunks[pkt.index] = bytes;
      if (asm.received >= asm.expected) {
        const blobParts = asm.chunks.filter((c): c is Uint8Array => c !== null) as BlobPart[];
        const blob = new Blob(blobParts);
        const dlUrl = URL.createObjectURL(blob);
        const a = document.createElement("a");
        a.href = dlUrl;
        a.download = asm.name;
        a.click();
        window.setTimeout(() => URL.revokeObjectURL(dlUrl), 5000);
        fsDownloadRef.current = null;
        showToast(`已下载远端文件：${asm.name}`, 3500);
      }
    }
  };

  return {
    fsOpen,
    setFsOpen,
    fsPath,
    fsParent,
    fsEntries,
    fsError,
    fsLoading,
    requestFSList,
    handleOpenFileBrowser,
    handleDownloadRemoteFile,
    handleCreateFolder,
    handleRenameEntry,
    handleDeleteEntry,
    handleUploadToDir,
    handleFSListPacket,
    handleFSOpPacket,
    handleFSFilePacket,
  };
}
