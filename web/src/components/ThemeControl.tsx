import { Contrast, Moon, Sun } from "lucide-react";
import { tr } from "../i18n/index.ts";
import type { ThemeMode } from "../lib/theme";
import { SegmentedControl } from "./ui";

export function ThemeControl({ value, onChange }: {
  value: ThemeMode;
  onChange: (mode: ThemeMode) => void;
}) {
  return (
    <SegmentedControl<ThemeMode>
      iconOnly
      ariaLabel={tr("theme")}
      value={value}
      onChange={onChange}
      options={[
        { value: "light", label: <Sun className="size-4" aria-hidden />, tip: tr("light") },
        { value: "dark", label: <Moon className="size-4" aria-hidden />, tip: tr("dark") },
        { value: "system", label: <Contrast className="size-4" aria-hidden />, tip: tr("system") },
      ]}
    />
  );
}
