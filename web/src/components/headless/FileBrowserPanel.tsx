import { useIsomorphicLayoutEffect } from "../../hooks/useIsomorphicLayoutEffect";
import { tr } from "../../i18n/index.ts";
import { defaultRangeExtractor, useVirtualizer, type Range } from "@tanstack/react-virtual";
import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import {
  ArrowUp,
  Check,
  ArrowLeft,
  ArrowRight,
  FolderOpen,
  File as FileIcon,
  Folder,
  FolderPlus,
  Pencil,
  RefreshCw,
  Trash2,
  Upload,
} from "lucide-react";
import type { FileEntry } from "../../lib/fileProtocol";
import { Button, InlineFeedback, Input } from "../ui";

interface FileBrowserPanelProps {
  local?: boolean;
  onReveal?: (entry: FileEntry) => void;
  canEdit?: boolean;
  canUpload?: boolean;
  canTransfer: boolean;
  onDragEntry: (entry: FileEntry | null) => void;
  connected: boolean;
  currentPath: string;
  parentPath: string;
  entries: FileEntry[];
  error: string;
  loading: boolean;
  onEditPath?: (path: string) => void;
  onNavigate: (path: string) => void;
  onTransfer: (entry: FileEntry) => void;
  onUploadToDir?: (files: FileList, dir: string) => void;
  onCreateFolder: (name: string) => void;
  onRename: (entry: FileEntry, newName: string) => void;
  onDelete: (entry: FileEntry) => void;
}

function formatBytes(n: number): string {
  if (n < 1024) return `${n} B`;
  if (n < 1024 * 1024) return `${(n / 1024).toFixed(1)} KB`;
  if (n < 1024 * 1024 * 1024) return `${(n / (1024 * 1024)).toFixed(1)} MB`;
  return `${(n / (1024 * 1024 * 1024)).toFixed(2)} GB`;
}

export function FileBrowserPanel({
  local,
  onReveal,
  canEdit,
  connected,
  canUpload,
  canTransfer,
  onDragEntry,
  currentPath,
  parentPath,
  entries,
  error,
  loading,
  onEditPath,
  onNavigate,
  onTransfer,
  onUploadToDir,
  onCreateFolder,
  onRename,
  onDelete,
}: FileBrowserPanelProps) {
  const [editingPath, setEditingPath] = useState(false);
  const uploadRef = useRef<HTMLInputElement | null>(null);
  const newFolderButton = useRef<HTMLButtonElement>(null);
  const [creatingFolder, setCreatingFolder] = useState(false);
  const [newFolderName, setNewFolderName] = useState("");
  const [renamingPath, setRenamingPath] = useState<string | null>(null);
  const [renameValue, setRenameValue] = useState("");
  const [deletingPath, setDeletingPath] = useState<string | null>(null);
  const [focusedPath, setFocusedPath] = useState<string | null>(null);
  const listRef = useRef<HTMLDivElement>(null);
  const pendingFocus = useRef<string | null>(null);
  const [draggingPath, setDraggingPath] = useState<string | null>(null);
  const virtual = entries.length > 100 && connected && !error;
  const indices = useMemo(() => new Map(entries.map((entry, index) => [entry.path, index])), [entries]);
  const activeIndex = focusedPath === null ? 0 : indices.get(focusedPath) ?? 0;
  const rows = useVirtualizer({
    enabled: virtual,
    count: entries.length,
    getScrollElement: () => listRef.current,
    getItemKey: useCallback((index: number) => entries[index].path, [entries]),
    estimateSize: () => 45,
    overscan: 6,
    // Keep the tab stop, editor and drag source mounted across scrolls.
    rangeExtractor: useCallback((range: Range) => {
      const keep = new Set(defaultRangeExtractor(range));
      keep.add(activeIndex);
      for (const path of [renamingPath, deletingPath, draggingPath]) {
        const index = path === null ? undefined : indices.get(path);
        if (index !== undefined) keep.add(index);
      }
      return [...keep].sort((a, b) => a - b);
    }, [activeIndex, indices, renamingPath, deletingPath, draggingPath]),
  });

  const visibleRows = virtual ? rows.getVirtualItems() : entries.map((_, index) => ({ index, start: 0 }));

  useIsomorphicLayoutEffect(() => {
    pendingFocus.current = null;
    listRef.current?.scrollTo(0, 0);
  }, [currentPath]);

  useIsomorphicLayoutEffect(() => {
    if (!pendingFocus.current || pendingFocus.current !== entries[activeIndex]?.path) return;
    const row = listRef.current?.querySelector<HTMLElement>(`[data-index="${activeIndex}"]`);
    if (row) {
      pendingFocus.current = null;
      row.focus();
    }
  });

  useEffect(() => {
    setCreatingFolder(false);
    setNewFolderName("");
    setRenamingPath(null);
    setRenameValue("");
    setDeletingPath(null);
    setEditingPath(false);
    setFocusedPath(null);
    setDraggingPath(null);
  }, [currentPath]);

  const closeCreateFolder = () => {
    setCreatingFolder(false);
    setNewFolderName("");
    newFolderButton.current?.focus();
  };

  const submitCreateFolder = () => {
    const trimmed = newFolderName.trim();
    if (!trimmed) return;
    closeCreateFolder();
    onCreateFolder(trimmed);
  };

  const startRename = (entry: FileEntry) => {
    setDeletingPath(null);
    setRenamingPath(entry.path);
    setRenameValue(entry.name);
  };

  const closeRename = (row: HTMLElement | null) => {
    setRenamingPath(null);
    setRenameValue("");
    row?.focus();
  };

  const submitRename = (entry: FileEntry, row: HTMLElement | null) => {
    const trimmed = renameValue.trim();
    closeRename(row);
    if (trimmed && trimmed !== entry.name) {
      onRename(entry, trimmed);
    }
  };

  const canModifyDir = connected && !loading && (canEdit ?? Boolean(currentPath && currentPath !== "/"));
  const Arrow = local ? ArrowRight : ArrowLeft;

  return (
    <div
      onKeyDown={(e) => {
        if (e.key === "Escape" && !e.nativeEvent.isComposing && e.nativeEvent.keyCode !== 229) setDeletingPath(null);
      }}
      className="relative flex-1 flex flex-col min-w-0 min-h-0 overflow-hidden bg-card"
    >
      <div className="min-w-0 px-3 py-2.5 bg-muted border-b border-border flex flex-wrap items-center justify-between gap-2 text-[12px]">
        <div className="flex items-center gap-2 min-w-0 flex-1 basis-40">
          <Button
            variant="secondary"
            size="xs"
            className="shrink-0"
            disabled={!connected || !parentPath}
            onClick={() => parentPath && onNavigate(parentPath)}
          >
            <ArrowUp className="w-3.5 h-3.5" />
            <span>{tr("up")}</span>
          </Button>
          {editingPath && onEditPath ? (
            <Input
              autoFocus
              aria-label={tr("editFolderPath")}
              className="min-w-0 flex-1 h-7 px-1.5 py-0 text-xs font-mono"
              defaultValue={currentPath}
              onFocus={(e) => e.currentTarget.select()}
              onBlur={() => setEditingPath(false)}
              onKeyDown={(e) => {
                if (e.nativeEvent.isComposing || e.nativeEvent.keyCode === 229) return;
                if (e.key !== "Enter" && e.key !== "Escape") return;
                e.preventDefault();
                e.stopPropagation();
                setEditingPath(false);
                const target = e.currentTarget.value.trim();
                if (e.key === "Enter" && target && connected && !loading) onEditPath(target);
              }}
            />
          ) : onEditPath && connected ? (
            <button
              type="button"
              disabled={loading}
              onClick={() => setEditingPath(true)}
              aria-label={tr("editFolderPath")}
              data-tip={currentPath}
              data-tip-truncate
              className="min-w-0 flex-1 h-7 text-left font-mono truncate rounded-md px-2 hover:bg-card text-muted-foreground select-text"
            >
              {currentPath || tr("home")}
            </button>
          ) : (
            <span
              className="font-mono text-muted-foreground truncate select-text"
              data-tip={currentPath}
              data-tip-truncate
            >
              {currentPath || (connected ? tr("home") : tr("waitingForConnection"))}
            </span>
          )}
        </div>

        <div className="ml-auto flex flex-wrap items-center gap-1.5">
          {!local && (
            <input
              ref={uploadRef}
              type="file"
              multiple
              className="hidden"
              onChange={(e) => {
                if (canUpload && e.target.files && e.target.files.length > 0) {
                  onUploadToDir?.(e.target.files, currentPath);
                  e.target.value = "";
                }
              }}
            />
          )}
          {canEdit !== false && (
            <Button
              ref={newFolderButton}
              variant="secondary"
              size="xs"
              disabled={!canModifyDir}
              onClick={() => {
                setCreatingFolder((v) => !v);
                setNewFolderName("");
              }}
            >
              <FolderPlus className="w-3.5 h-3.5" />
              <span>{tr("newFolder")}</span>
            </Button>
          )}
          {!local && (
            <Button variant="primary" size="xs" disabled={!canUpload} onClick={() => uploadRef.current?.click()}>
              <Upload className="w-3.5 h-3.5" />
              <span>{tr("uploadHere")}</span>
            </Button>
          )}
          <Button
            variant="ghost"
            size="icon-xs"
            disabled={!connected}
            onClick={() => onNavigate(currentPath)}
            data-tip={tr("refreshDirectory")}
            aria-label={tr("refreshDirectory")}
          >
            <RefreshCw className={`w-3.5 h-3.5 ${loading ? "animate-spin" : ""}`} />
          </Button>
        </div>
      </div>

      {creatingFolder && (
        <div className="px-3 py-2 bg-muted/70 border-b border-border flex items-center gap-2">
          <Input
            type="text"
            autoFocus
            aria-label={tr("enterFolderName")}
            value={newFolderName}
            onChange={(e) => setNewFolderName(e.target.value)}
            onKeyDown={(e) => {
              if (e.nativeEvent.isComposing || e.nativeEvent.keyCode === 229) return;
              if (e.key === "Enter") submitCreateFolder();
              if (e.key === "Escape") {
                e.stopPropagation();
                closeCreateFolder();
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
            onClick={closeCreateFolder}
          >
            {tr("cancel")}
          </Button>
        </div>
      )}

      <div ref={listRef} className="min-w-0 min-h-0 flex-1 overflow-y-auto overflow-x-hidden">
        {error ? (
          <InlineFeedback tone="error" className="p-8 text-center text-[13px]">{error}</InlineFeedback>
        ) : !connected ? (
          <div role="status" className="p-8 text-center text-[13px] text-muted-foreground">
            {tr("openingFileManager")}
          </div>
        ) : entries.length === 0 ? (
          <div role="status" className="p-8 text-center text-[13px] text-muted-foreground">
            {loading ? tr("loadingDirectory") : tr(local ? "localFolderEmpty" : "emptyFolderHint")}
          </div>
        ) : (
          <div className="relative divide-y divide-border/60" style={virtual ? { height: rows.getTotalSize() } : undefined}>
            {visibleRows.map(({ index, start }) => {
              const entry = entries[index];
              const isRenaming = renamingPath === entry.path;
              const isDeleting = deletingPath === entry.path;
              const tabIndex = activeIndex === index ? 0 : -1;
              return (
                <div
                  key={entry.path}
                  role="group"
                  aria-label={entry.name}
                  data-file-row
                  data-index={index}
                  ref={virtual ? rows.measureElement : undefined}
                  style={virtual ? { position: "absolute", top: 0, width: "100%", transform: `translateY(${start}px)` } : undefined}
                  tabIndex={tabIndex}
                  onFocus={() => setFocusedPath(entry.path)}
                  onKeyDown={(e) => {
                    if (isRenaming || e.nativeEvent.isComposing || e.nativeEvent.keyCode === 229) return;
                    const row = e.currentTarget;
                    let next: number;
                    switch (e.key) {
                      case "ArrowUp": next = index - 1; break;
                      case "ArrowDown": next = index + 1; break;
                      case "Home": next = 0; break;
                      case "End": next = entries.length - 1; break;
                      case "F2":
                        if (!canModifyDir) return;
                        e.preventDefault();
                        startRename(entry);
                        return;
                      case "Enter":
                        if (e.target !== row || loading) return;
                        e.preventDefault();
                        if (entry.is_dir) onNavigate(entry.path);
                        else if (canTransfer) onTransfer(entry);
                        return;
                      default: return;
                    }
                    e.preventDefault();
                    if (!entries[next]) return;
                    if (virtual) rows.scrollToIndex(next, { align: "auto" });
                    const mounted = listRef.current?.querySelector<HTMLElement>(`[data-index="${next}"]`);
                    if (mounted) mounted.focus();
                    else {
                      pendingFocus.current = entries[next].path;
                      setFocusedPath(entries[next].path);
                    }
                  }}
                  className="min-w-0 px-3 py-2 flex flex-wrap items-center justify-between gap-2 hover:bg-muted focus-visible:outline focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-ring text-[13px]"
                >
                  {isRenaming ? (
                    <div className="flex items-center gap-2 flex-1 min-w-0">
                      <Input
                        type="text"
                        autoFocus
                        aria-label={tr("rename")}
                        value={renameValue}
                        onChange={(e) => setRenameValue(e.target.value)}
                        onKeyDown={(e) => {
                          if (e.nativeEvent.isComposing || e.nativeEvent.keyCode === 229) return;
                          const row = e.currentTarget.closest<HTMLElement>("[data-file-row]");
                          if (e.key === "Enter") submitRename(entry, row);
                          if (e.key === "Escape") {
                            e.stopPropagation();
                            closeRename(row);
                          }
                        }}
                        className="h-7 min-w-0 flex-1 text-[12px]"
                      />
                      <Button variant="primary" size="xs" onClick={(e) => submitRename(entry, e.currentTarget.closest("[data-file-row]"))}>
                        <Check className="w-3 h-3" />
                        <span>{tr("save")}</span>
                      </Button>
                      <Button
                        variant="ghost"
                        size="xs"
                        onClick={(e) => closeRename(e.currentTarget.closest("[data-file-row]"))}
                      >
                        {tr("cancel")}
                      </Button>
                    </div>
                  ) : (
                    <>
                      <button
                        type="button"
                        tabIndex={-1}
                        disabled={loading || (!entry.is_dir && !canTransfer)}
                        draggable={canTransfer}
                        onDragStart={(e) => {
                          e.dataTransfer.effectAllowed = "copy";
                          e.dataTransfer.setData("text/plain", entry.name);
                          setDraggingPath(entry.path);
                          onDragEntry(entry);
                        }}
                        onDragEnd={() => { setDraggingPath(null); onDragEntry(null); }}
                        onClick={(event) => {
                          if (entry.is_dir) onNavigate(entry.path);
                          else if (event.detail === 0) onTransfer(entry); // keyboard or assistive activation
                        }}
                        onDoubleClick={entry.is_dir ? undefined : () => onTransfer(entry)}
                        className="flex items-center gap-2.5 min-w-0 flex-1 basis-24 text-left disabled:cursor-default disabled:opacity-60"
                      >
                        {entry.is_dir ? (
                          <Folder className="w-4 h-4 text-warning shrink-0" />
                        ) : (
                          <FileIcon className="w-4 h-4 text-muted-foreground shrink-0" />
                        )}
                        <span
                          className="min-w-0 truncate text-card-foreground"
                          data-tip={entry.name}
                          data-tip-truncate
                        >
                          {entry.name}
                        </span>
                      </button>
                      <div className="ml-auto flex flex-wrap items-center justify-end gap-1.5">
                        {!entry.is_dir && !isDeleting && (
                          <span className="font-mono tabular-nums text-[11px] text-muted-foreground mr-1">
                            {formatBytes(entry.size)}
                          </span>
                        )}
                        {isDeleting ? (
                          <>
                            <span className="text-[11px] text-error-text mr-1">
                              {tr("deleteThisItem")}
                            </span>
                            <Button
                              variant="danger"
                              size="xs"
                              tabIndex={tabIndex}
                              onClick={() => {
                                onDelete(entry);
                                setDeletingPath(null);
                              }}
                            >
                              {tr("delete")}
                            </Button>
                            <Button variant="ghost" size="xs" tabIndex={tabIndex} onClick={() => setDeletingPath(null)}>
                              {tr("cancel")}
                            </Button>
                          </>
                        ) : (
                          <>
                            <Button
                              variant="secondary"
                              size="xs"
                              tabIndex={tabIndex}
                              disabled={!canTransfer}
                              data-tip={entry.is_dir ? tr(local ? "uploadAsZip" : "downloadAsZip") : undefined}
                              onClick={() => onTransfer(entry)}
                            >
                              <Arrow className="w-3.5 h-3.5 max-sm:rotate-90" />
                              <span>{entry.is_dir ? "ZIP" : tr(local ? "uploadLocal" : "download")}</span>
                            </Button>
                            {onReveal && (
                              <Button
                                variant="ghost"
                                size="icon-xs"
                                tabIndex={tabIndex}
                                data-tip={tr("revealLocal")}
                                aria-label={tr("revealLocal")}
                                onClick={() => onReveal(entry)}
                              >
                                <FolderOpen className="size-3.5" />
                              </Button>
                            )}
                            {canModifyDir && (
                              <>
                                <Button
                                  variant="ghost"
                                  size="icon-xs"
                                  tabIndex={tabIndex}
                                  data-tip={tr("rename")}
                                  aria-label={tr("rename")}
                                  onClick={() => startRename(entry)}
                                >
                                  <Pencil className="w-3.5 h-3.5" />
                                </Button>
                                <Button
                                  variant="ghost"
                                  size="icon-xs"
                                  tabIndex={tabIndex}
                                  data-tip={tr("delete")}
                                  aria-label={tr("delete")}
                                  className="text-error-text hover:bg-error-surface/60 hover:text-error-text"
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
            })}
          </div>
        )}
      </div>
    </div>
  );
}
