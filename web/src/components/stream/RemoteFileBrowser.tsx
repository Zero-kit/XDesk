import { useRef } from "react";
import { ArrowUp, Download, File as FileIcon, Folder, RefreshCw, Upload, X } from "lucide-react";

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
}: RemoteFileBrowserProps) {
  const uploadRef = useRef<HTMLInputElement | null>(null);
  if (!open) return null;

  return (
    <div
      className="fixed inset-0 z-50 bg-black/50 backdrop-blur-sm flex items-center justify-center p-4 cursor-default"
      onClick={(e) => {
        e.stopPropagation();
        onClose();
      }}
      onMouseDown={(e) => e.stopPropagation()}
      onMouseUp={(e) => e.stopPropagation()}
      onMouseMove={(e) => e.stopPropagation()}
      onWheel={(e) => e.stopPropagation()}
    >
      <div
        className="w-full max-w-2xl max-h-[75vh] bg-light-surface dark:bg-dark-surface border border-light-border dark:border-dark-border rounded-xl shadow-xl flex flex-col overflow-hidden"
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
            <button
              type="button"
              onClick={() => uploadRef.current?.click()}
              className="inline-flex items-center gap-1 px-2.5 py-1 rounded-md bg-light-on-surface dark:bg-dark-on-surface text-light-surface dark:text-dark-surface text-[12px] font-medium hover:opacity-90"
            >
              <Upload className="w-3.5 h-3.5" />
              <span>上传到此目录</span>
            </button>
            <button
              type="button"
              onClick={() => onNavigate(currentPath)}
              title="刷新目录"
              className="p-1.5 rounded-md hover:bg-light-border/60 dark:hover:bg-dark-border/60 text-light-muted-text dark:text-dark-muted-text"
            >
              <RefreshCw className={`w-4 h-4 ${loading ? "animate-spin" : ""}`} />
            </button>
            <button
              type="button"
              onClick={onClose}
              className="p-1.5 rounded-md hover:bg-light-border/60 dark:hover:bg-dark-border/60 text-light-muted-text dark:text-dark-muted-text"
            >
              <X className="w-4 h-4" />
            </button>
          </div>
        </div>

        <div className="px-4 py-2 bg-light-surface-subtle dark:bg-dark-surface-subtle border-b border-light-border dark:border-dark-border flex items-center gap-2 text-[12px]">
          <button
            type="button"
            disabled={!parentPath}
            onClick={() => parentPath && onNavigate(parentPath)}
            className="inline-flex items-center gap-1 px-2 py-1 rounded border border-light-border dark:border-dark-border text-light-on-surface dark:text-dark-on-surface disabled:opacity-40"
          >
            <ArrowUp className="w-3.5 h-3.5" />
            <span>上级</span>
          </button>
          <span className="font-mono text-light-muted-text dark:text-dark-muted-text truncate" title={currentPath}>
            {currentPath || "主目录"}
          </span>
        </div>

        <div className="flex-1 overflow-y-auto divide-y divide-light-border/60 dark:divide-dark-border/60">
          {error ? (
            <div className="p-6 text-center text-[13px] text-error-text dark:text-hud-danger">{error}</div>
          ) : entries.length === 0 ? (
            <div className="p-6 text-center text-[13px] text-light-muted-text dark:text-dark-muted-text">
              {loading ? "正在读取目录…" : "目录为空"}
            </div>
          ) : (
            entries.map((entry) => (
              <div
                key={entry.path}
                className="px-4 py-2 flex items-center justify-between gap-3 hover:bg-light-border/40 dark:hover:bg-dark-border/40 text-[13px]"
              >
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
                <div className="flex items-center gap-3 shrink-0">
                  {!entry.is_dir && (
                    <span className="font-mono text-[11px] text-light-muted-text dark:text-dark-muted-text">
                      {formatBytes(entry.size)}
                    </span>
                  )}
                  {!entry.is_dir && (
                    <button
                      type="button"
                      onClick={() => onDownload(entry)}
                      className="inline-flex items-center gap-1 px-2 py-0.5 rounded border border-light-border dark:border-dark-border text-[11px] text-light-on-surface dark:text-dark-on-surface hover:bg-light-border/60 dark:hover:bg-dark-border/60"
                    >
                      <Download className="w-3 h-3" />
                      <span>下载</span>
                    </button>
                  )}
                </div>
              </div>
            ))
          )}
        </div>
      </div>
    </div>
  );
}
