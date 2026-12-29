import { tr } from "../../i18n/index.ts";
import { useMemo, useState } from "react";
import { ArrowDown, ArrowUp } from "lucide-react";
import { Button, Checkbox, InlineFeedback, Input, Select } from "../ui";
import { invokeTauriStrict } from "../../lib/platform";
import type { LocalHostConfig } from "../../lib/prefs";
import { useSubmitLock } from "../../hooks/useSubmitLock";

type Feedback = { text: string; tone: "info" | "success" | "error" };

export function LauncherSettings({
  items,
  onChange,
  windows,
  pending,
}: {
  pending: boolean;
  items: LocalHostConfig["launchers"];
  onChange: (items: LocalHostConfig["launchers"]) => void;
  windows: boolean;
}) {
  const [kind, setKind] = useState<"steam" | "app">("app");
  const [name, setName] = useState("");
  const [target, setTarget] = useState("");
  const [editing, setEditing] = useState<number | null>(null);
  const [icon, setIcon] = useState("");
  const [feedback, setFeedback] = useState<Feedback>();
  const [games, setGames] = useState<typeof items>([]);
  const [selected, setSelected] = useState<string[]>([]);
  const [scanning, setScanning] = useState(false);
  const launch = useSubmitLock();
  const existing = useMemo(() => new Set(items.filter(item => item.kind === "steam").map(item => item.target)), [items]);
  const chosen = useMemo(() => new Set(selected.filter(id => !existing.has(id))), [existing, selected]);
  const atLimit = items.length + chosen.size >= 32;
  const clear = () => {
    setEditing(null);
    setName("");
    setTarget("");
    setIcon("");
    setFeedback(undefined);
  };
  const pick = async () => {
    try {
      const app = await invokeTauriStrict<{ target: string; name: string; icon: string } | null>("choose_launcher");
      if (app) {
        setName(app.name.slice(0, 40));
        setTarget(app.target);
        setIcon(app.icon);
        setFeedback(undefined);
      }
    } catch (e) {
      setFeedback({ text: String(e), tone: "error" });
    }
  };
  const scan = async () => {
    setScanning(true);
    setGames([]);
    setFeedback(undefined);
    try {
      const found = await invokeTauriStrict<typeof items>("steam_games");
      setSelected([]);
      setGames(found);
      setFeedback(found.length ? undefined : { text: tr("noInstalledGamesFound"), tone: "info" });
    } catch (e) {
      setFeedback({ text: String(e), tone: "error" });
    } finally {
      setScanning(false);
    }
  };
  const move = (i: number, by: number) => {
    const copy = [...items];
    [copy[i], copy[i + by]] = [copy[i + by], copy[i]];
    onChange(copy);
  };
  const test = (index: number, itemName: string) => launch.run(async signal => {
    setFeedback(undefined);
    try {
      await invokeTauriStrict("test_launcher", { index });
      if (!signal.aborted) setFeedback({ text: tr("launchPrefix") + itemName, tone: "success" });
    } catch (e) {
      if (!signal.aborted) setFeedback({ text: String(e), tone: "error" });
    }
  });
  const path = target.trim();
  const valid =
    kind === "steam"
      ? /^[1-9]\d{0,9}$/.test(path) && Number(path) <= 4294967295
      : windows
        ? /^[a-z]:[\\/].+\.exe$/i.test(path)
        : /^\/[^/].+/.test(path);
  const duplicate = items.some((item, i) => i !== editing && item.kind === kind && item.target === path);
  return (
    <section className="launcher-editor space-y-3 text-sm">
      <header className="flex flex-wrap items-center gap-2">
        <h2 className="section-title">{tr("appGameLauncher")}</h2>
        <span className="mr-auto secondary-text tabular-nums">{items.length} / 32</span>
        <Button size="md" disabled={editing !== null || scanning || items.length >= 32} aria-busy={scanning} onClick={scan}>
          {tr(scanning ? "working" : "scanSteam")}
        </Button>
      </header>
      <p className="secondary-text">{tr("launcherHelp")}</p>
      {items.map((item, i) => (
        <div
          key={`${item.kind}:${item.target}`}
          className="flex flex-wrap items-center gap-2 border-b border-border  pb-3"
        >
          {item.icon && <img className="shrink-0" width={20} height={20} alt="" src={"data:image/png;base64," + item.icon} />}
          <div className="flex min-w-0 flex-[1_1_12rem] flex-col gap-0.5">
            <span className="truncate" data-tip={item.name} data-tip-truncate>
              {item.name}
            </span>
            <span className="truncate text-muted-foreground  text-xs" data-tip={item.target} data-tip-truncate>
              {item.kind === "steam" && "Steam · "}
              {item.target}
            </span>
          </div>
          <div className="ml-auto flex max-w-full flex-wrap justify-end gap-1">
            <Button size="xs" disabled={!i || editing !== null} aria-label={tr("moveUp")} data-tip={tr("moveUp")} onClick={() => move(i, -1)}>
              <ArrowUp aria-hidden className="size-3.5" />
            </Button>
            <Button
              size="xs"
              disabled={i === items.length - 1 || editing !== null}
              aria-label={tr("moveDown")} data-tip={tr("moveDown")}
              onClick={() => move(i, 1)}
            >
              <ArrowDown aria-hidden className="size-3.5" />
            </Button>
            <Button
              size="xs"
              disabled={pending || launch.pending}
              onClick={() => void test(i, item.name)}
            >
              {tr("test")}
            </Button>
            <Button
              size="xs"
              onClick={() => {
                setEditing(i);
                setName(item.name);
                setTarget(item.target);
                setKind(item.kind);
                setIcon(item.icon || "");
              }}
            >
              {tr("edit")}
            </Button>
            <Button size="xs" variant="danger" disabled={editing !== null} onClick={() => onChange(items.filter((_, j) => i !== j))}>
              {tr("remove")}
            </Button>
          </div>
        </div>
      ))}
      <div className="launcher-fields">
        <Select
          aria-label={tr("itemType")}
          data-tip={tr("itemType")}
          value={kind}
          onValueChange={(next) => {
            setKind(next === "steam" ? "steam" : "app");
            setTarget("");
            setIcon("");
          }}
          options={[
            { value: "app", label: tr("app") },
            { value: "steam", label: tr("steamGame") },
          ]}
        />
        <Input
          className="w-full"
          placeholder={tr("displayName")}
          aria-label={tr("displayName")}
          maxLength={40}
          value={name}
          onChange={(e) => setName(e.target.value)}
        />
        <Input
          className="launcher-target w-full"
          aria-label={tr("launchTarget")}
          value={target}
          onChange={(e) => {
            setTarget(e.target.value);
            setIcon("");
          }}
          placeholder={kind === "steam" ? "Steam App ID" : windows ? tr("fullPathToLocalExe") : tr("absolutePathToAppOrExecutable")}
        />
        <div className="launcher-actions flex flex-wrap items-center justify-end gap-2">
          {kind === "app" && <Button size="md" onClick={pick}>{tr("chooseApp")}</Button>}
          <Button
            size="md"
            variant="primary"
            disabled={!valid || !name.trim() || duplicate || (editing === null && items.length >= 32)}
            onClick={() => {
              const entry = { name: name.trim(), kind, target: path, icon };
              onChange(editing === null ? [...items, entry] : items.map((item, i) => (i === editing ? entry : item)));
              clear();
            }}
          >
            {editing === null ? tr("add") : tr("save")}
          </Button>
          {editing !== null && <Button size="md" onClick={clear}>{tr("cancel")}</Button>}
        </div>
      </div>
      {feedback && <InlineFeedback tone={feedback.tone} className="text-[13px]">{feedback.text}</InlineFeedback>}
      {!!games.length && (
        <div className="space-y-2">
          <div className="max-h-48 space-y-0.5 overflow-y-auto rounded-md border border-border  p-1">
            {games.map((g) => (
              <label key={g.target} className="flex cursor-pointer items-center gap-2 rounded px-2 py-1.5 text-[13px] hover:bg-muted  has-[:disabled]:cursor-default has-[:disabled]:opacity-50">
                <Checkbox
                  checked={chosen.has(g.target)}
                  disabled={existing.has(g.target) || (atLimit && !chosen.has(g.target))}
                  onCheckedChange={(checked) =>
                    setSelected(checked ? [...selected, g.target] : selected.filter((id) => id !== g.target))
                  }
                />
                <span className="min-w-0 truncate" data-tip={g.name} data-tip-truncate>{g.name}</span>
              </label>
            ))}
          </div>
          <div className="flex flex-wrap items-center gap-2">
            <Button
              variant="primary"
              disabled={!chosen.size || editing !== null || chosen.size + items.length > 32}
              onClick={() => {
                onChange([
                  ...items,
                  ...games
                    .filter(g => chosen.has(g.target))
                    .map((g) => ({ ...g, name: g.name.slice(0, 40) })),
                ]);
                setGames([]);
              }}
            >
              {tr("addSelectedGames", chosen.size)}
            </Button>
            <Button variant="secondary" onClick={() => setGames([])}>{tr("close")}</Button>
          </div>
        </div>
      )}
      {path && (!valid || duplicate) && (
        <p className="text-xs text-warning-text">{duplicate ? tr("alreadyAdded") : tr("checkThePathOrGameId")}</p>
      )}
    </section>
  );
}
