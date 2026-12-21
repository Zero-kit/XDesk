import { tr } from "../i18n/index.ts";
import { useEffect, useReducer, useRef, useState } from "react";
import type { RemoteFSEntry, StreamControlPacket } from "../lib/streamControl";
import { Transfers } from "../lib/transfers";

interface UseRemoteFileBrowserOptions {
  sendCtrl: (jsonText: string) => boolean;
  buffered: () => number;
  showToast: (msg: string, durationMs?: number) => void;
}

export function useRemoteFileBrowser({ sendCtrl, buffered, showToast }: UseRemoteFileBrowserOptions) {
  const [fsOpen, setFsOpen] = useState(false);
  const [fsPath, setFsPath] = useState("");
  const [fsParent, setFsParent] = useState("");
  const [fsEntries, setFsEntries] = useState<RemoteFSEntry[]>([]);
  const [fsError, setFsError] = useState("");
  const [fsLoading, setFsLoading] = useState(false);
  const fsPathRef = useRef("");
  const [queue] = useState(() => new Transfers());
  const [, redraw] = useReducer((x) => x + 1, 0);
  queue.changed = redraw;
  queue.send = sendCtrl;
  queue.buffered = buffered;
  queue.refresh = (dir) => {
    if (dir === fsPathRef.current) requestFSList(dir);
  };
  useEffect(
    () => () => {
      queue.changed = () => {};
      queue.reset();
    },
    [queue],
  );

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
    queue.add([{ name: entry.name, path: entry.path }]);
  };

  const handleCreateFolder = (name: string) => {
    const trimmed = name.trim();
    if (!trimmed) return;
    const dir = fsPathRef.current;
    if (!dir || dir === "/") {
      showToast(tr("cannotCreateFoldersInTheRoot"), 3000);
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
    queue.add(Array.from(files, (file) => ({ file, dir })));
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
      showToast(pkt.type === "fs.mkdir.res" ? tr("remoteFolderCreated") : tr("remoteFileOperationSucceeded"), 2500);
      requestFSList(fsPathRef.current);
    } else {
      showToast(tr("operationFailed", pkt.error || tr("unknownError")), 3500);
    }
  };

  const handleFSFilePacket = (pkt: StreamControlPacket) => queue.receive(pkt);

  return {
    queue,
    resetDownloads: () => queue.reset(),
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
