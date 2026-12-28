import { tr } from "../i18n/index.ts";
import { useRef, useState } from "react";
import type { FileEntry, FilePacket } from "../lib/fileProtocol";
import { useTransfers, type TransferChannel } from "./useTransfers";

interface UseRemoteFileBrowserOptions extends TransferChannel {
  showToast: (msg: string, durationMs?: number, tone?: "success" | "error") => void;
}

export function useRemoteFileBrowser({ sendCtrl, buffered, showToast }: UseRemoteFileBrowserOptions) {
  const [fsPath, setFsPath] = useState("");
  const [fsParent, setFsParent] = useState("");
  const [fsEntries, setFsEntries] = useState<FileEntry[]>([]);
  const [fsError, setFsError] = useState("");
  const [fsLoading, setFsLoading] = useState(false);
  const fsPathRef = useRef("");
  const queue = useTransfers({ sendCtrl, buffered });
  queue.refresh = (dir) => {
    if (dir === fsPathRef.current) requestFSList(dir);
  };
  const requestFSList = (path: string) => {
    setFsLoading(true);
    setFsError("");
    if (!sendCtrl(JSON.stringify({ type: "fs.list", path }))) {
      setFsLoading(false);
      setFsError(tr("connectionInterrupted"));
    }
  };

  const handleDownloadRemoteFile = (entry: FileEntry) => {
    queue.add([{ name: entry.name, path: entry.path }]);
  };

  const sendOperation = (packet: Record<string, string>) => {
    if (!sendCtrl(JSON.stringify(packet))) showToast(tr("connectionInterrupted"));
  };

  const handleCreateFolder = (name: string) => {
    const trimmed = name.trim();
    if (!trimmed) return;
    const dir = fsPathRef.current;
    if (!dir || dir === "/") {
      showToast(tr("cannotCreateFoldersInTheRoot"), 3000);
      return;
    }
    sendOperation({ type: "fs.mkdir", dir, name: trimmed });
  };

  const handleRenameEntry = (entry: FileEntry, newName: string) => {
    const trimmed = newName.trim();
    if (!trimmed || trimmed === entry.name) return;
    sendOperation({ type: "fs.rename", path: entry.path, new_name: trimmed });
  };

  const handleDeleteEntry = (entry: FileEntry) => {
    sendOperation({ type: "fs.delete", path: entry.path });
  };

  const handleUploadToDir = (files: FileList, dir: string) => {
    queue.add(Array.from(files, (file) => ({ file, dir })));
  };

  const handleFSListPacket = (pkt: FilePacket) => {
    setFsLoading(false);
    setFsError(pkt.error || "");
    if (pkt.error) return;
    const nextPath = pkt.path || "";
    fsPathRef.current = nextPath;
    setFsPath(nextPath);
    setFsParent(pkt.parent || "");
    setFsEntries(Array.isArray(pkt.entries) ? pkt.entries : []);
  };

  const handleFSOpPacket = (pkt: FilePacket) => {
    if (pkt.ok) {
      showToast(pkt.type === "fs.mkdir.res" ? tr("remoteFolderCreated") : tr("remoteFileOperationSucceeded"), 2500, "success");
      requestFSList(fsPathRef.current);
    } else {
      showToast(tr("operationFailed", pkt.error || tr("unknownError")), 3500);
    }
  };

  return {
    queue,
    fsPath,
    fsParent,
    fsEntries,
    fsError,
    fsLoading,
    requestFSList,
    handleDownloadRemoteFile,
    handleCreateFolder,
    handleRenameEntry,
    handleDeleteEntry,
    handleUploadToDir,

    receive(pkt: FilePacket) {
      switch (pkt.type) {
        case "fs.list.res":
          handleFSListPacket(pkt);
          break;
        case "fs.mkdir.res":
        case "fs.delete.res":
        case "fs.rename.res":
        case "fs.op.res":
          handleFSOpPacket(pkt);
          break;
        default:
          queue.receive(pkt);
      }
    },
  };
}
