import { useEffect, useRef, useState } from "react";
import { Languages } from "lucide-react";
import { DropdownMenuContent, DropdownMenuItem } from "../components/ui";
import { languagePreference, setLanguage, tr } from "./index.ts";
import { accountSyncActive, updateAccountSync } from "../lib/accountSync.ts";

export function LanguageSelect() {
  const [open, setOpen] = useState(false);
  const root = useRef<HTMLDivElement>(null);
  const trigger = useRef<HTMLButtonElement>(null);
  const menu = useRef<HTMLDivElement>(null);
  const choice = languagePreference();
  const options = [
    { id: "system", label: tr("systemLanguage") },
    { id: "zh-CN", label: "简体中文" },
    { id: "en-US", label: "English" },
  ] as const;

  useEffect(() => {
    if (!open) return;
    menu.current?.querySelector<HTMLButtonElement>('[aria-checked="true"]')?.focus({ preventScroll: true });
    const dismiss = (event: Event) => {
      if (!root.current?.contains(event.target as Node)) setOpen(false);
    };
    document.addEventListener("pointerdown", dismiss, true);
    document.addEventListener("focusin", dismiss);
    return () => {
      document.removeEventListener("pointerdown", dismiss, true);
      document.removeEventListener("focusin", dismiss);
    };
  }, [open]);

  const close = () => {
    setOpen(false);
    trigger.current?.focus({ preventScroll: true });
  };

  return (
    <div
      ref={root}
      className="relative shrink-0"
      onKeyDown={(event) => {
        const { key } = event;
        if (key === "Escape" && open) {
          event.stopPropagation();
          close();
          return;
        }
        if (!["ArrowDown", "ArrowUp", "Home", "End"].includes(key)) return;
        event.preventDefault();
        const buttons = menu.current?.querySelectorAll("button");
        if (!buttons) return setOpen(true);
        const index = Array.from(buttons).findIndex(button => button === document.activeElement);
        const next = key === "Home" ? 0 : key === "End" ? buttons.length - 1
          : (index + (key === "ArrowDown" ? 1 : -1) + buttons.length) % buttons.length;
        buttons[next]?.focus();
      }}
    >
      <button
        ref={trigger}
        type="button"
        aria-label={tr("language")}
        aria-haspopup="menu"
        aria-expanded={open}
        data-tip={`${tr("language")} · ${options.find(option => option.id === choice)?.label}`}
        onClick={() => setOpen(!open)}
        className="inline-flex h-8 w-8 items-center justify-center rounded border border-light-border dark:border-dark-border bg-light-surface dark:bg-dark-surface text-light-muted-text dark:text-dark-muted-text hover:bg-light-surface-subtle dark:hover:bg-dark-surface-subtle aria-expanded:text-light-on-surface dark:aria-expanded:text-dark-on-surface"
      >
        <Languages className="h-4 w-4" aria-hidden />
      </button>
      {open && (
        <DropdownMenuContent menuRef={menu} className="absolute right-0 top-full mt-1.5">
          {options.map(({ id, label }) => (
            <DropdownMenuItem key={id} checked={choice === id} active={choice === id}
              onClick={() => {
                if (accountSyncActive()) updateAccountSync({ language: id === "zh-CN" ? "zh" : id === "en-US" ? "en" : "auto" });
                else setLanguage(id);
                close();
              }}>
              <span lang={id === "system" ? undefined : id}>{label}</span>
            </DropdownMenuItem>
          ))}
        </DropdownMenuContent>
      )}
    </div>
  );
}
