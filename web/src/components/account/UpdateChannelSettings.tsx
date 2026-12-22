import { createContext, useContext } from "react";
import { tr } from "../../i18n/index.ts";
import type { UpdateChannel } from "../../lib/updater";
import { Card, SegmentedControl, SettingRow } from "../ui";

export const UpdateChannelContext = createContext<{
  channel: UpdateChannel;
  disabled: boolean;
  select: (channel: UpdateChannel) => void;
} | null>(null);

export function UpdateChannelSettings() {
  const settings = useContext(UpdateChannelContext);
  if (!settings) return null;

  return (
    <Card>
      <SettingRow
        title={tr("updateChannel")}
        description={tr("updateChannelHelp")}
        control={
          <SegmentedControl
            ariaLabel={tr("updateChannel")}
            value={settings.channel}
            onChange={settings.select}
            options={[
              { value: "stable", label: tr("stableChannel"), disabled: settings.disabled },
              { value: "preview", label: tr("previewChannel"), disabled: settings.disabled },
            ]}
          />
        }
      />
    </Card>
  );
}
