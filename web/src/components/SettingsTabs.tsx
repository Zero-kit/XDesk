import * as Tabs from "@radix-ui/react-tabs";
import { createContext, useContext, useRef, type ComponentProps, type ReactNode } from "react";
import { useIsomorphicLayoutEffect } from "../hooks/useIsomorphicLayoutEffect";

const SelectedTab = createContext("");
const PanelActive = createContext(true);

export function SettingsRoot({ value, ...props }: ComponentProps<typeof Tabs.Root> & { value: string }) {
  return <SelectedTab.Provider value={value}><Tabs.Root value={value} {...props} /></SelectedTab.Provider>;
}

export function useSettingsPanelActive() {
  return useContext(PanelActive);
}

export function SettingsTabs({ label, sections }: {
  label: string;
  sections: ReadonlyArray<readonly [string, string]>;
}) {
  return (
    <Tabs.List aria-label={label} className="choice-list flex gap-1 p-1">
      {sections.map(([id, title]) => (
        <Tabs.Trigger key={id} value={id} className="choice-item px-3 py-1.5 text-sm">
          {title}
        </Tabs.Trigger>
      ))}
    </Tabs.List>
  );
}

export function SettingsPanel({ value, children }: { value: string; children: ReactNode }) {
  const active = useContext(SelectedTab) === value;
  // Retain drafts on return, without running effects for panels never opened.
  const visited = useRef(false);
  useIsomorphicLayoutEffect(() => {
    if (active) visited.current = true;
  }, [active]);
  return (
    <Tabs.Content value={value} forceMount hidden={!active} className="settings-panel space-y-4 data-[state=inactive]:hidden">
      <PanelActive.Provider value={active}>{(active || visited.current) && children}</PanelActive.Provider>
    </Tabs.Content>
  );
}
