import * as Tabs from "@radix-ui/react-tabs";
import type { ReactNode } from "react";

export function SettingsTabs({ label, sections }: {
  label: string;
  sections: ReadonlyArray<readonly [string, string]>;
}) {
  return (
    <Tabs.List aria-label={label} className="flex flex-wrap gap-1 rounded-md border border-light-border bg-light-surface-subtle p-1 dark:border-dark-border dark:bg-dark-surface-subtle">
      {sections.map(([id, title]) => (
        <Tabs.Trigger key={id} value={id} className="rounded-sm px-3 py-1.5 text-sm text-light-muted-text data-[state=active]:bg-light-surface data-[state=active]:font-medium data-[state=active]:text-light-on-surface dark:text-dark-muted-text dark:data-[state=active]:bg-dark-surface dark:data-[state=active]:text-dark-on-surface">
          {title}
        </Tabs.Trigger>
      ))}
    </Tabs.List>
  );
}

export function SettingsPanel({ value, children }: { value: string; children: ReactNode }) {
  return <Tabs.Content value={value} forceMount className="space-y-4 data-[state=inactive]:hidden">{children}</Tabs.Content>;
}

export const SettingsRoot = Tabs.Root;
