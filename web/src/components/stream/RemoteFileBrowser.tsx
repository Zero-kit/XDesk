import { tr } from "../../i18n/index.ts";
import { useEffect, useRef, useState } from "react";
import {
  ArrowUp,
  Check,
  Download,
  File as FileIcon,
  Folder,
  FolderPlus,
  Pencil,
  RefreshCw,
  Trash2,
  Upload,
  X,
} from "lucide-react";
import { Button, Input } from "../ui";

import type { RemoteFSEntry } from "../../lib/streamControl";

interface RemoteFileBrowserProps {
  open: boolean;
  currentPath: string;
  deviceOs: string;
  parentPath: string;
  entries: RemoteFSEntry[];
  error: string;
  loading: boolean;
  onClose: () => void;
  onNavigate: (path: string) => void;
  onDownload: (entry: RemoteFSEntry) => void;
  onUploadToDir: (files: FileList, dir: string) => void;
  onCreateFolder: (name: string) => void;
  onRename: (entry: RemoteFSEntry, newName: string) => void;
  onDelete: (entry: RemoteFSEntry) => void;
}

function formatBytes(n: number): string {
  if (n < 1024) return `${n} B`;
  if (n < 1024 * 1024) return `${(n / 1024).toFixed(1)} KB`;
  if (n < 1024 * 1024 * 1024) return `${(n / (1024 * 1024)).toFixed(1)} MB`;
  return `${(n / (1024 * 1024 * 1024)).toFixed(2)} GB`;
}

export function RemoteFileBrowser({
  open,
  currentPath,
  deviceOs,
  parentPath,
  entries,
  error,
  loading,
  onClose,
  onNavigate,
  onDownload,
  onUploadToDir,
  onCreateFolder,
  onRename,
  onDelete,
}: RemoteFileBrowserProps) {
  const uploadRef = useRef<HTMLInputElement | null>(null);
  const [creatingFolder, setCreatingFolder] = useState(false);
  const [newFolderName, setNewFolderName] = useState("");
  const [renamingPath, setRenamingPath] = useState<string | null>(null);
  const [renameValue, setRenameValue] = useState("");
  const [deletingPath, setDeletingPath] = useState<string | null>(null);

  const [dragging, setDragging] = useState(false);

  useEffect(() => {
    setDragging(false);
    setCreatingFolder(false);
    setNewFolderName("");
    setRenamingPath(null);
    setRenameValue("");
    setDeletingPath(null);
  }, [currentPath, open]);

  useEffect(() => {
    if (!open) return;
    // Handle local shortcuts before the stream's window-level keyboard listener.
    const onKeyDown = (e: KeyboardEvent) => {
      e.stopPropagation();
      if (e.key !== "Escape" || e.isComposing || e.keyCode === 229 || e.repeat) return;
      e.preventDefault();
      if (deletingPath) setDeletingPath(null);
      else if (renamingPath) setRenamingPath(null);
      else if (creatingFolder) setCreatingFolder(false);
      else onClose();
    };
    const keepPasteLocal = (e: ClipboardEvent) => e.stopPropagation();
    document.addEventListener("keydown", onKeyDown);
    document.addEventListener("paste", keepPasteLocal);
    return () => {
      document.removeEventListener("keydown", onKeyDown);
      document.removeEventListener("paste", keepPasteLocal);
    };
  }, [open, onClose, creatingFolder, renamingPath, deletingPath]);

  if (!open) return null;

  const submitCreateFolder = () => {
    const trimmed = newFolderName.trim();
    if (!trimmed) return;
    onCreateFolder(trimmed);
    setCreatingFolder(false);
    setNewFolderName("");
  };

  const submitRename = (entry: RemoteFSEntry) => {
    const trimmed = renameValue.trim();
    if (trimmed && trimmed !== entry.name) {
      onRename(entry, trimmed);
    }
    setRenamingPath(null);
    setRenameValue("");
  };

  const canModifyDir = Boolean(currentPath && currentPath !== "/");

  const canUpload = Boolean(currentPath && !loading && !error && !(currentPath === "/" && /^win/i.test(deviceOs)));

  return (
    <div
      onDragOver={(e) => {
        e.stopPropagation();
        e.preventDefault();
        const allowed = canUpload && e.dataTransfer.types.includes("Files");
        e.dataTransfer.dropEffect = allowed ? "copy" : "none";
        setDragging(allowed);
      }}
      onDragLeave={(e) => {
        e.stopPropagation();
        if (!(e.relatedTarget instanceof Node && e.currentTarget.contains(e.relatedTarget))) setDragging(false);
      }}
      onDrop={(e) => {
        e.stopPropagation();
        e.preventDefault();
        setDragging(false);
        if (canUpload && e.dataTransfer.files.length) onUploadToDir(e.dataTransfer.files, currentPath);
      }}
      className="fixed inset-0 z-50 bg-black/50 backdrop-blur-sm flex items-center justify-center p-4 cursor-default animate-backdrop-enter"
      onClick={(e) => {
        e.stopPropagation();
        onClose();
      }}
      onMouseDown={(e) => e.stopPropagation()}
      onMouseUp={(e) => e.stopPropagation()}
      onMouseMove={(e) => e.stopPropagation()}
      onWheel={(e) => e.stopPropagation()}
      onTouchStart={(e) => e.stopPropagation()}
      onTouchMove={(e) => e.stopPropagation()}
      onTouchEnd={(e) => e.stopPropagation()}
    >
      <div
        role="dialog"
        aria-label={tr("remoteFiles")}
        className="relative w-full max-w-2xl max-h-[75vh] bg-light-surface dark:bg-dark-surface border border-light-border dark:border-dark-border rounded-xl shadow-xl flex flex-col overflow-hidden animate-modal-enter"
        onClick={(e) => e.stopPropagation()}
      >
        {dragging && canUpload && (
          <div className="absolute inset-0 z-10 pointer-events-none flex flex-col items-center justify-center gap-1 p-4 bg-light-surface/95 dark:bg-dark-surface/95 text-sm text-light-on-surface dark:text-dark-on-surface">
            <Upload className="h-5 w-5" />
            {tr("dropToUploadHere")}
            <span className="max-w-full truncate font-mono text-xs">{currentPath}</span>
          </div>
        )}
        <div className="px-4 py-3 border-b border-light-border dark:border-dark-border flex flex-wrap items-center justify-between gap-2">
          <div className="flex items-center gap-2 min-w-0">
            <Folder className="w-4 h-4 text-amber-500 dark:text-amber-400 shrink-0" />
            <span className="text-[14px] font-semibold text-light-on-surface dark:text-dark-on-surface truncate">
              {tr("remoteFiles")}
            </span>
          </div>
          <div className="ml-auto flex flex-wrap items-center justify-end gap-1.5 max-sm:[&>button]:px-1.5">
            <input
              ref={uploadRef}
              type="file"
              multiple
              className="hidden"
              onChange={(e) => {
                if (canUpload && e.target.files && e.target.files.length > 0) {
                  onUploadToDir(e.target.files, currentPath);
                  e.target.value = "";
                }
              }}
            />
            <Button
              variant="secondary"
              size="sm"
              disabled={!canModifyDir}
              onClick={() => {
                setCreatingFolder((v) => !v);
                setNewFolderName("");
              }}
            >
              <FolderPlus className="w-3.5 h-3.5" />
              <span>{tr("newFolder")}</span>
            </Button>
            <Button variant="primary" size="sm" disabled={!canUpload} onClick={() => uploadRef.current?.click()}>
              <Upload className="w-3.5 h-3.5" />
              <span>{tr("uploadHere")}</span>
            </Button>
            <Button variant="ghost" size="xs" onClick={() => onNavigate(currentPath)} data-tip={tr("refreshDirectory")} aria-label={tr("refreshDirectory")} className="!p-1.5">
              <RefreshCw className={`w-4 h-4 ${loading ? "animate-spin" : ""}`} />
            </Button>
            <Button variant="ghost" size="xs" onClick={onClose} data-tip={tr("close")} aria-label={tr("close")} className="!p-1.5">
              <X className="w-4 h-4" />
            </Button>
          </div>
        </div>

        <div className="px-4 py-2 bg-light-surface-subtle dark:bg-dark-surface-subtle border-b border-light-border dark:border-dark-border flex items-center gap-2 text-[12px]">
          <Button variant="secondary" size="xs" className="shrink-0" disabled={!parentPath} onClick={() => parentPath && onNavigate(parentPath)}>
            <ArrowUp className="w-3.5 h-3.5" />
            <span>{tr("up")}</span>
          </Button>
          <span className="font-mono text-light-muted-text dark:text-dark-muted-text truncate" data-tip={currentPath} data-tip-truncate>
            {currentPath || tr("home")}
          </span>
        </div>

        {creatingFolder && (
          <div className="px-4 py-2 bg-light-surface-subtle/70 dark:bg-dark-surface-subtle/70 border-b border-light-border dark:border-dark-border flex items-center gap-2">
            <Input
              type="text"
              autoFocus
              value={newFolderName}
              onChange={(e) => setNewFolderName(e.target.value)}
              onKeyDown={(e) => {
                e.stopPropagation();
                if (e.nativeEvent.isComposing || e.nativeEvent.keyCode === 229) return;
                if (e.key === "Enter") submitCreateFolder();
                if (e.key === "Escape") {
                  setCreatingFolder(false);
                  setNewFolderName("");
                }
              }}
              placeholder={tr("enterFolderName")}
              className="h-7 min-w-0 flex-1 text-[12px]"
            />
            <Button variant="primary" size="xs" onClick={submitCreateFolder}>
              <Check className="w-3.5 h-3.5" />
              <span>{tr("create")}</span>
            </Button>
            <Button
              variant="ghost"
              size="xs"
              onClick={() => {
                setCreatingFolder(false);
                setNewFolderName("");
              }}
            >
              {tr("cancel")}
            </Button>
          </div>
        )}

        <div className="flex-1 overflow-y-auto divide-y divide-light-border/60 dark:divide-dark-border/60">
          {error ? (
            <div className="p-6 text-center text-[13px] text-error-text dark:text-hud-danger">{error}</div>
          ) : entries.length === 0 ? (
            <div className="p-6 text-center text-[13px] text-light-muted-text dark:text-dark-muted-text">
              {loading ? tr("loadingDirectory") : tr("emptyDirectory")}
            </div>
          ) : (
            entries.map((entry) => {
              const isRenaming = renamingPath === entry.path;
              const isDeleting = deletingPath === entry.path;
              return (
                <div
                  key={entry.path}
                  className="px-4 py-2 flex flex-wrap items-center justify-between gap-2 hover:bg-light-surface-subtle dark:hover:bg-dark-surface-subtle text-[13px]"
                >
                  {isRenaming ? (
                    <div className="flex items-center gap-2 flex-1 min-w-0">
                      <Input
                        type="text"
                        autoFocus
                        value={renameValue}
                        onChange={(e) => setRenameValue(e.target.value)}
                        onKeyDown={(e) => {
                          e.stopPropagation();
                          if (e.nativeEvent.isComposing || e.nativeEvent.keyCode === 229) return;
                          if (e.key === "Enter") submitRename(entry);
                          if (e.key === "Escape") {
                            setRenamingPath(null);
                            setRenameValue("");
                          }
                        }}
                        className="h-7 min-w-0 flex-1 text-[12px]"
                      />
                      <Button variant="primary" size="xs" onClick={() => submitRename(entry)}>
                        <Check className="w-3 h-3" />
                        <span>{tr("save")}</span>
                      </Button>
                      <Button
                        variant="ghost"
                        size="xs"
                        onClick={() => {
                          setRenamingPath(null);
                          setRenameValue("");
                        }}
                      >
                        {tr("cancel")}
                      </Button>
                    </div>
                  ) : (
                    <>
                      <button
                        type="button"
                        onClick={() => (entry.is_dir ? onNavigate(entry.path) : onDownload(entry))}
                        className="flex items-center gap-2.5 min-w-0 flex-1 basis-36 text-left"
                      >
                        {entry.is_dir ? (
                          <Folder className="w-4 h-4 text-amber-500 dark:text-amber-400 shrink-0" />
                        ) : (
                          <FileIcon className="w-4 h-4 text-light-muted-text dark:text-dark-muted-text shrink-0" />
                        )}
                        <span className="truncate text-light-on-surface dark:text-dark-on-surface" data-tip={entry.name} data-tip-truncate>
                          {entry.name}
                        </span>
                      </button>
                      <div className="ml-auto flex flex-wrap items-center justify-end gap-1.5">
                        {!entry.is_dir && !isDeleting && (
                          <span className="font-mono text-[11px] text-light-muted-text dark:text-dark-muted-text mr-1">
                            {formatBytes(entry.size)}
                          </span>
                        )}
                        {isDeleting ? (
                          <>
                            <span className="text-[11px] text-error-text dark:text-hud-danger mr-1">{tr("deleteThisItem")}</span>
                            <Button
                              variant="danger"
                              size="xs"
                              onClick={() => {
                                onDelete(entry);
                                setDeletingPath(null);
                              }}
                            >
                              {tr("delete")}
                            </Button>
                            <Button variant="ghost" size="xs" onClick={() => setDeletingPath(null)}>
                              {tr("cancel")}
                            </Button>
                          </>
                        ) : (
                          <>
                            <Button
                              variant="secondary"
                              size="xs"
                              data-tip={entry.is_dir ? tr("downloadAsZip") : undefined}
                              onClick={() => onDownload(entry)}
                            >
                              <Download className="w-3 h-3" />
                              <span>{entry.is_dir ? "ZIP" : tr("download")}</span>
                            </Button>
                            {canModifyDir && (
                              <>
                                <Button
                                  variant="ghost"
                                  size="xs"
                                  data-tip={tr("rename")} aria-label={tr("rename")}
                                  className="!px-1.5"
                                  onClick={() => {
                                    setDeletingPath(null);
                                    setRenamingPath(entry.path);
                                    setRenameValue(entry.name);
                                  }}
                                >
                                  <Pencil className="w-3.5 h-3.5" />
                                </Button>
                                <Button
                                  variant="ghost"
                                  size="xs"
                                  data-tip={tr("delete")} aria-label={tr("delete")}
                                  className="!px-1.5 text-error-text dark:text-hud-danger hover:bg-error-surface/60 dark:hover:bg-hud-danger-bg"
                                  onClick={() => {
                                    setRenamingPath(null);
                                    setDeletingPath(entry.path);
                                  }}
                                >
                                  <Trash2 className="w-3.5 h-3.5" />
                                </Button>
                              </>
                            )}
                          </>
                        )}
                      </div>
                    </>
                  )}
                </div>
              );
            })
          )}
        </div>
      </div>
    </div>
  );
}
