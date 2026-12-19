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

export interface RemoteFSEntry {
  name: string;
  path: string;
  is_dir: boolean;
  size: number;
  mod_time: number;
}

interface RemoteFileBrowserProps {
  open: boolean;
  currentPath: string;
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

  useEffect(() => {
    setCreatingFolder(false);
    setNewFolderName("");
    setRenamingPath(null);
    setRenameValue("");
    setDeletingPath(null);
  }, [currentPath, open]);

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

  return (
    <div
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
        className="w-full max-w-2xl max-h-[75vh] bg-light-surface dark:bg-dark-surface border border-light-border dark:border-dark-border rounded-xl shadow-xl flex flex-col overflow-hidden animate-modal-enter"
        onClick={(e) => e.stopPropagation()}
      >
        <div className="px-4 py-3 border-b border-light-border dark:border-dark-border flex items-center justify-between gap-2">
          <div className="flex items-center gap-2 min-w-0">
            <Folder className="w-4 h-4 text-online shrink-0" />
            <span className="text-[14px] font-semibold text-light-on-surface dark:text-dark-on-surface truncate">
              远端文件管理
            </span>
          </div>
          <div className="flex items-center gap-1.5">
            <input
              ref={uploadRef}
              type="file"
              multiple
              className="hidden"
              onChange={(e) => {
                if (e.target.files && e.target.files.length > 0) {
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
              <span>新建文件夹</span>
            </Button>
            <Button variant="primary" size="sm" onClick={() => uploadRef.current?.click()}>
              <Upload className="w-3.5 h-3.5" />
              <span>上传到此目录</span>
            </Button>
            <Button variant="ghost" size="xs" onClick={() => onNavigate(currentPath)} title="刷新目录" className="!p-1.5">
              <RefreshCw className={`w-4 h-4 ${loading ? "animate-spin" : ""}`} />
            </Button>
            <Button variant="ghost" size="xs" onClick={onClose} title="关闭" className="!p-1.5">
              <X className="w-4 h-4" />
            </Button>
          </div>
        </div>

        <div className="px-4 py-2 bg-light-surface-subtle dark:bg-dark-surface-subtle border-b border-light-border dark:border-dark-border flex items-center gap-2 text-[12px]">
          <Button variant="secondary" size="xs" disabled={!parentPath} onClick={() => parentPath && onNavigate(parentPath)}>
            <ArrowUp className="w-3.5 h-3.5" />
            <span>上级</span>
          </Button>
          <span className="font-mono text-light-muted-text dark:text-dark-muted-text truncate" title={currentPath}>
            {currentPath || "主目录"}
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
                if (e.key === "Enter") submitCreateFolder();
                if (e.key === "Escape") {
                  setCreatingFolder(false);
                  setNewFolderName("");
                }
              }}
              placeholder="输入新文件夹名称…"
              className="h-7 flex-1 text-[12px]"
            />
            <Button variant="primary" size="xs" onClick={submitCreateFolder}>
              <Check className="w-3.5 h-3.5" />
              <span>创建</span>
            </Button>
            <Button
              variant="ghost"
              size="xs"
              onClick={() => {
                setCreatingFolder(false);
                setNewFolderName("");
              }}
            >
              取消
            </Button>
          </div>
        )}

        <div className="flex-1 overflow-y-auto divide-y divide-light-border/60 dark:divide-dark-border/60">
          {error ? (
            <div className="p-6 text-center text-[13px] text-error-text dark:text-hud-danger">{error}</div>
          ) : entries.length === 0 ? (
            <div className="p-6 text-center text-[13px] text-light-muted-text dark:text-dark-muted-text">
              {loading ? "正在读取目录…" : "目录为空"}
            </div>
          ) : (
            entries.map((entry) => {
              const isRenaming = renamingPath === entry.path;
              const isDeleting = deletingPath === entry.path;
              return (
                <div
                  key={entry.path}
                  className="px-4 py-2 flex items-center justify-between gap-3 hover:bg-light-surface-subtle dark:hover:bg-dark-surface-subtle text-[13px]"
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
                          if (e.key === "Enter") submitRename(entry);
                          if (e.key === "Escape") {
                            setRenamingPath(null);
                            setRenameValue("");
                          }
                        }}
                        className="h-7 flex-1 text-[12px]"
                      />
                      <Button variant="primary" size="xs" onClick={() => submitRename(entry)}>
                        <Check className="w-3 h-3" />
                        <span>保存</span>
                      </Button>
                      <Button
                        variant="ghost"
                        size="xs"
                        onClick={() => {
                          setRenamingPath(null);
                          setRenameValue("");
                        }}
                      >
                        取消
                      </Button>
                    </div>
                  ) : (
                    <>
                      <button
                        type="button"
                        onClick={() => (entry.is_dir ? onNavigate(entry.path) : onDownload(entry))}
                        className="flex items-center gap-2.5 min-w-0 flex-1 text-left"
                      >
                        {entry.is_dir ? (
                          <Folder className="w-4 h-4 text-online shrink-0" />
                        ) : (
                          <FileIcon className="w-4 h-4 text-light-muted-text dark:text-dark-muted-text shrink-0" />
                        )}
                        <span className="truncate text-light-on-surface dark:text-dark-on-surface" title={entry.name}>
                          {entry.name}
                        </span>
                      </button>
                      <div className="flex items-center gap-1.5 shrink-0">
                        {!entry.is_dir && !isDeleting && (
                          <span className="font-mono text-[11px] text-light-muted-text dark:text-dark-muted-text mr-1">
                            {formatBytes(entry.size)}
                          </span>
                        )}
                        {isDeleting ? (
                          <>
                            <span className="text-[11px] text-error-text dark:text-hud-danger mr-1">确认删除？</span>
                            <Button
                              variant="danger"
                              size="xs"
                              onClick={() => {
                                onDelete(entry);
                                setDeletingPath(null);
                              }}
                            >
                              删除
                            </Button>
                            <Button variant="ghost" size="xs" onClick={() => setDeletingPath(null)}>
                              取消
                            </Button>
                          </>
                        ) : (
                          <>
                            <Button
                              variant="secondary"
                              size="xs"
                              title={entry.is_dir ? "打包为 ZIP 下载" : "下载文件"}
                              onClick={() => onDownload(entry)}
                            >
                              <Download className="w-3 h-3" />
                              <span>{entry.is_dir ? "ZIP" : "下载"}</span>
                            </Button>
                            {canModifyDir && (
                              <>
                                <Button
                                  variant="ghost"
                                  size="xs"
                                  title="重命名"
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
                                  title="删除"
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
