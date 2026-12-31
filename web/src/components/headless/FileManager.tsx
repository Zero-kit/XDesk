import { useEffect, useRef, useState, type DragEvent } from "react";
import { Download, FileText, FolderOpen, HardDrive, House, Monitor } from "lucide-react";
import { tr } from "../../i18n";
import type { useRemoteFileBrowser } from "../../hooks/useRemoteFileBrowser";
import { ArchiveError, canChooseFolder, chooseFolder, browseFolder, joinLocalPath, type LocalFolder, type LocalItem } from "../../lib/localFiles";
import { isTauriRuntime } from "../../lib/platform";
import type { FileEntry } from "../../lib/fileProtocol";
import { Button } from "../ui";
import { FileBrowserPanel } from "./FileBrowserPanel";

interface ManagerProps {
  fs: ReturnType<typeof useRemoteFileBrowser>;
  deviceOs: string;
  connected: boolean;
  error: string;
  notify: (msg: string) => void;
}

type Pane = "local" | "remote";
type Drag = { side: "local"; item: LocalItem } | { side: "remote"; entry: FileEntry };

const fileNames = new Intl.Collator(undefined, { numeric: true });

const shortcuts = [
  ["home", "home", House],
  ["desktop", "localDesktop", Monitor],
  ["downloads", "localDownloads", Download],
  ["documents", "localDocuments", FileText],
] as const;

const heading =
  "min-w-0 flex flex-wrap items-center gap-x-2 gap-y-1 px-3 py-[3px] min-h-9 shrink-0 border-b border-border text-[13px] font-semibold";
const muted = "text-muted-foreground ";
// Side-by-side panes share the taller heading when the local actions wrap.
const pane =
  "relative min-w-0 min-h-0 overflow-hidden flex flex-col sm:row-span-2 sm:supports-[grid-template-rows:subgrid]:grid sm:grid-cols-1 sm:grid-rows-subgrid bg-card ";

export function FileManager({ fs, deviceOs, connected, error, notify }: ManagerProps) {
  const [folders, setFolders] = useState<LocalFolder[]>([]);
  const local = folders.at(-1);
  const activeFolder = useRef(local);
  activeFolder.current = local;
  const [items, setItems] = useState<LocalItem[]>([]);
  const [packing, setPacking] = useState<string>();
  const archive = useRef<AbortController>();
  useEffect(() => () => archive.current?.abort(), [connected, fs.fsPath, error]);
  const [busy, setBusy] = useState(isTauriRuntime);
  const initial = useRef<Promise<LocalFolder>>();
  useEffect(() => {
    if (!isTauriRuntime()) return;
    let cancelled = false;
    initial.current ??= browseFolder("home");
    initial.current.then(
      (folder) => {
        if (!cancelled) setFolders([folder]);
      },
      () => {
        if (!cancelled) setBusy(false);
      },
    );
    return () => {
      cancelled = true;
    };
  }, []);
  const [localError, setLocalError] = useState(false);
  const [revision, setRevision] = useState(0);
  const [highlight, setHighlight] = useState<Pane>();
  const drag = useRef<Drag | null>(null);
  const picker = useRef<HTMLInputElement>(null);

  const folderMode = canChooseFolder();
  const remoteDir = fs.fsPath;
  const canUpload = Boolean(
    connected && !packing && !error && !fs.fsLoading && remoteDir && !(remoteDir === "/" && /^win/i.test(deviceOs)),
  );

  useEffect(() => {
    if (!local) return;
    let cancelled = false;
    setBusy(true);
    setLocalError(false);
    setItems([]);
    local
      .list()
      .then((entries) => {
        if (!cancelled)
          setItems(
            entries.sort(
              (a, b) =>
                Number(b.is_dir) - Number(a.is_dir) || fileNames.compare(a.name, b.name),
            ),
          );
      })
      .catch(() => {
        if (!cancelled) setLocalError(true);
      })
      .finally(() => {
        if (!cancelled) setBusy(false);
      });
    return () => {
      cancelled = true;
    };
  }, [local, revision]);

  const selectFolder = async (open = chooseFolder) => {
    setBusy(true);
    try {
      const picked = await open();
      if (picked) setFolders([picked]);
      return picked;
    } catch (e) {
      if (!(e instanceof DOMException && e.name === "AbortError")) notify(tr("localFolderFailed"));
    } finally {
      setBusy(false);
    }
  };

  const locked = busy || !!packing;
  const jump = (target: string) => {
    if (!locked) void selectFolder(() => browseFolder(target));
  };

  const openLocal = async (item: LocalItem) => {
    if (!local || !item.is_dir || busy) return;
    if (local.drives) return jump(item.name);
    try {
      const child = await local.child(item.name);
      setFolders([...folders, child]);
    } catch {
      notify(tr("localFolderFailed"));
    }
  };

  const upload = async (item: LocalItem) => {
    if (!canUpload || busy || local?.drives || archive.current) return;
    if (item.is_dir && local) {
      const controller = new AbortController();
      archive.current = controller;
      setPacking(tr("scanningFolder"));
      try {
        const { folderArchive } = await import("../../lib/folderArchive");
        const source = await folderArchive(await local.child(item.name), item.name, controller.signal,
          (percent, bytes) => setPacking(tr("packingFolder", percent, Math.ceil(bytes / 1048576))));
        if (controller.signal.aborted) source.release?.();
        else fs.queue.add([{ ...source, dir: remoteDir }]);
      } catch (error) {
        if (!controller.signal.aborted) {
          notify(tr(error instanceof ArchiveError ? error.key :
            error instanceof DOMException && error.name === "QuotaExceededError" ? "archiveStorage" : "archiveFailed"));
        }
      } finally {
        archive.current = undefined;
        setPacking(undefined);
      }
      return;
    }
    let release: (() => void) | undefined;
    try {
      const lease = await local?.pin?.();
      release = lease?.release;
      const source = lease?.folder ?? local;
      const file = source ? await source.file(item) : item.file;
      if (file) {
        fs.queue.add([{ file, dir: remoteDir, release }]);
        release = undefined;
      }
    } catch {
      notify(tr("localFolderFailed"));
    } finally {
      release?.();
    }
  };

  const localAction = async (action: "mkdir" | "rename" | "delete" | "reveal", name: string, newName?: string) => {
    if (!local?.action) return;
    try {
      await local.action(action, name, newName);
      if (action !== "reveal" && activeFolder.current === local) setRevision((v) => v + 1);
    } catch (error) {
      notify(tr("operationFailed", String(error)));
    }
  };

  const download = async (entry: FileEntry) => {
    if (!connected || fs.fsLoading || busy || local?.drives) return;
    if (!local && !isTauriRuntime()) return fs.handleDownloadRemoteFile(entry);
    const target = local ?? (await selectFolder());
    if (!target) return;
    let lease: Awaited<ReturnType<NonNullable<LocalFolder["pin"]>>> | undefined;
    try {
      lease = await target.pin?.();
    } catch {
      notify(tr("localFolderFailed"));
      return;
    }
    const name = entry.name + (entry.is_dir ? ".zip" : "");
    fs.queue.add([
      {
        path: entry.path,
        name,
        release: lease?.release,
        save: async (chunks, signal) => {
          await (lease?.folder ?? target).save(name, chunks, signal);
          if (!signal.aborted && activeFolder.current === target) setRevision((v) => v + 1);
        },
      },
    ]);
  };

  function dropZone(side: Pane) {
    const accepts = (event: DragEvent) =>
      side === "local"
        ? connected && !busy && !!local && !local.drives && drag.current?.side === "remote"
        : canUpload && (drag.current?.side === "local" || event.dataTransfer.types.includes("Files"));
    return {
      onDragOver(event: DragEvent) {
        event.preventDefault();
        const ok = accepts(event);
        event.dataTransfer.dropEffect = ok ? "copy" : "none";
        setHighlight(ok ? side : undefined);
      },
      onDragLeave(event: DragEvent) {
        if (!(event.relatedTarget instanceof Node && event.currentTarget.contains(event.relatedTarget)))
          setHighlight(undefined);
      },
      onDrop(event: DragEvent) {
        event.preventDefault();
        setHighlight(undefined);
        const source = drag.current;
        const ok = accepts(event);
        drag.current = null;
        if (!ok) return;
        if (source?.side === "local") void upload(source.item);
        else if (source?.side === "remote") void download(source.entry);
        else if (event.dataTransfer.files.length) fs.handleUploadToDir(event.dataTransfer.files, remoteDir);
      },
    };
  }

  const hasLocalView = !!local || items.length > 0;
  const choose = () => (folderMode ? void selectFolder() : picker.current?.click());
  const chooseLabel = isTauriRuntime()
    ? tr("browseFolder")
    : folderMode
      ? tr(local ? "switchFolder" : "selectLocalFolder")
      : tr("selectLocalFiles");
  const path = local?.path || tr("browserDownloads");
  const entryPath = (item: LocalItem) => local?.drives ? item.name : joinLocalPath(path, item.name);
  return (
    <div
      className="grid min-w-0 min-h-0 overflow-x-hidden overflow-y-auto flex-1 grid-cols-1 grid-rows-2 sm:grid-rows-[auto_minmax(0,1fr)] sm:grid-cols-2 gap-px sm:gap-y-0 bg-border"
      onDragEnd={() => {
        drag.current = null;
        setHighlight(undefined);
      }}
    >
      <section aria-label={tr("localPane")} className={pane} {...dropZone("local")}>
        <div className={heading}>
          <span className="inline-flex items-center gap-2">
            <HardDrive className="size-4 shrink-0" />
            {tr("localPane")}
          </span>
          {packing && (
            <div className="inline-flex items-center gap-1">
              <span role="status" className={`text-[11px] font-normal ${muted}`}>{packing}</span>
              <Button size="xs" variant="secondary" onClick={() => archive.current?.abort()}>{tr("cancel")}</Button>
            </div>
          )}
          <input
            type="file"
            multiple
            hidden
            ref={picker}
            onChange={(e) => {
              const files = Array.from(e.target.files ?? []);
              setItems(files.map((file) => ({ name: file.name, size: file.size, is_dir: false, file })));
              e.target.value = "";
            }}
          />
          <div className="ml-auto flex flex-wrap items-center justify-end gap-x-2 gap-y-1 empty:hidden">
            {isTauriRuntime() && (
              <div className="flex flex-wrap items-center gap-0.5">
                {shortcuts.map(([target, key, Icon]) => (
                  <Button
                    key={target}
                    size="xs"
                    variant="ghost"
                    className="px-1.5"
                    disabled={locked}
                    aria-label={tr(key)}
                    data-tip={tr(key)}
                    onClick={() => jump(target)}
                  >
                    <Icon className="size-3.5" />
                  </Button>
                ))}
              </div>
            )}
            {hasLocalView && (
              <Button variant="ghost" size="xs" disabled={locked} onClick={choose}>
                <FolderOpen className="size-3.5" />
                {chooseLabel}
              </Button>
            )}
          </div>
        </div>
        {hasLocalView ? (
          <FileBrowserPanel
            local
            connected
            loading={busy}
            error={localError ? tr("localFolderFailed") : ""}
            canTransfer={canUpload && !busy && !local?.drives}
            canEdit={!!local?.action && !busy && !packing}
            currentPath={path}
            parentPath={folders.at(-2)?.path ?? (!locked ? local?.parent : "") ?? ""}
            onEditPath={isTauriRuntime() && !locked ? jump : undefined}
            entries={items.map(item => ({ ...item, path: entryPath(item) }))}
            onNavigate={(target) => {
              if (target === path) setRevision((v) => v + 1);
              else if (target === local?.parent) jump(target);
              else if (target === folders.at(-2)?.path) setFolders(folders.slice(0, -1));
              else {
                const item = items.find(item => entryPath(item) === target);
                if (item) void openLocal(item);
              }
            }}
            onDragEntry={(entry) => {
              drag.current = entry ? { side: "local", item: entry } : null;
            }}
            onTransfer={upload}
            onCreateFolder={(name) => void localAction("mkdir", name)}
            onRename={(entry, name) => void localAction("rename", entry.name, name)}
            onDelete={(entry) => void localAction("delete", entry.name)}
            onReveal={local?.action ? (entry) => void localAction("reveal", entry.name) : undefined}
          />
        ) : busy ? (
          <div role="status" className={`m-auto text-xs ${muted}`}>
            {tr("loadingDirectory")}
          </div>
        ) : (
          <div className={`flex flex-1 min-h-0 flex-col justify-center items-center px-5 gap-3 text-center ${muted}`}>
            <FolderOpen className="size-8 max-sm:hidden" strokeWidth={1.4} />
            <p className="max-w-64 text-xs leading-relaxed">{tr(folderMode ? "dualPaneHelp" : "browserFilesHelp")}</p>
            <Button variant="primary" size="sm" disabled={locked} onClick={choose}>
              {chooseLabel}
            </Button>
          </div>
        )}
        {highlight === "local" && <DropHint text={tr("dropToDownload")} />}
      </section>
      <section aria-label={tr("remotePane")} className={pane} {...dropZone("remote")}>
        <div className={heading}>
          <Monitor className="size-4 shrink-0" />
          {tr("remotePane")}
        </div>
        <FileBrowserPanel
          canTransfer={!busy && !fs.fsLoading && !local?.drives}
          connected={connected}
          currentPath={fs.fsPath}
          parentPath={fs.fsParent}
          entries={fs.fsEntries}
          error={error}
          loading={fs.fsLoading}
          canUpload={canUpload}
          onDragEntry={(entry) => {
            drag.current = entry ? { side: "remote", entry } : null;
          }}
          onEditPath={fs.requestFSList}
          onNavigate={fs.requestFSList}
          onTransfer={download}
          onUploadToDir={fs.handleUploadToDir}
          onCreateFolder={fs.handleCreateFolder}
          onRename={fs.handleRenameEntry}
          onDelete={fs.handleDeleteEntry}
        />
        {highlight === "remote" && <DropHint text={tr("dropToUploadHere")} />}
      </section>
    </div>
  );
}

function DropHint({ text }: { text: string }) {
  return (
    <div className="pointer-events-none absolute inset-0 flex items-center justify-center bg-online/10 ring-2 ring-inset ring-online">
      <span className="rounded-md bg-card border border-online px-3 py-2 text-[13px] shadow-md">
        {text}
      </span>
    </div>
  );
}
