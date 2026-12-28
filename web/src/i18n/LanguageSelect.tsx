import { Languages } from "lucide-react";
import { DropdownMenu, DropdownMenuTrigger, DropdownMenuContent, DropdownMenuItem } from "../components/ui";
import { languagePreference, setLanguage, tr } from "./index.ts";
import { accountSyncActive, updateAccountSync } from "../lib/accountSync.ts";

export function LanguageSelect() {
  const choice = languagePreference();
  const options = [
    { id: "system", label: tr("systemLanguage") },
    { id: "zh-CN", label: "简体中文" },
    { id: "en-US", label: "English" },
  ] as const;

  return (
    <DropdownMenu>
      <DropdownMenuTrigger asChild>
        <button
          type="button"
          aria-label={tr("language")}
          data-tip={`${tr("language")} · ${options.find(option => option.id === choice)?.label}`}
          className="inline-flex size-8 shrink-0 items-center justify-center rounded-md border border-border bg-card text-muted-foreground hover:bg-muted aria-expanded:text-foreground"
        >
          <Languages className="size-4" aria-hidden />
        </button>
      </DropdownMenuTrigger>
      <DropdownMenuContent className="z-[110]">
        {options.map(({ id, label }) => (
          <DropdownMenuItem key={id} checked={choice === id}
            onClick={() => {
              if (accountSyncActive()) updateAccountSync({ language: id === "zh-CN" ? "zh" : id === "en-US" ? "en" : "auto" });
              else setLanguage(id);
            }}>
            <span lang={id === "system" ? undefined : id}>{label}</span>
          </DropdownMenuItem>
        ))}
      </DropdownMenuContent>
    </DropdownMenu>
  );
}
