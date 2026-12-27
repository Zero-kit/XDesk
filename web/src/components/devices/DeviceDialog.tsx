import * as Dialog from "@radix-ui/react-dialog";
import type { ReactNode } from "react";
import { tr } from "../../i18n/index.ts";
import type { Device } from "../../lib/api";
import { formatOsName } from "../../lib/deviceOs";
import { Button } from "../ui";

export function deviceVersionLabel(version = "") {
  const value = version.trim().replace(/^v/i, "");
  return value ? "v" + value : "";
}

export function DeviceDialogContent({ children }: { children: ReactNode }) {
  return (
    <Dialog.Portal>
      <Dialog.Overlay className="fixed inset-0 z-50 bg-black/50 backdrop-blur-sm animate-backdrop-enter" />
      <Dialog.Content className="fixed left-1/2 top-1/2 z-50 flex max-h-[calc(100dvh-2rem)] w-[calc(100%-2rem)] max-w-sm flex-col gap-4 overflow-y-auto rounded-xl border border-light-border bg-light-surface p-5 shadow-xl animate-modal-enter [translate:-50%_-50%] dark:border-dark-border dark:bg-dark-surface text-light-on-surface dark:text-dark-on-surface [&>*]:shrink-0">
        {children}
      </Dialog.Content>
    </Dialog.Portal>
  );
}

export function DeviceDetailsDialog({ device, onClose }: { device: Device; onClose: () => void }) {
  const display = [device.resolution, device.refresh_rate > 0 && `${device.refresh_rate} Hz`].filter(Boolean).join(" · ");
  const fields = [
    [tr("deviceName"), device.name],
    [tr("deviceId"), device.id],
    [tr("deviceSystem"), formatOsName(device.os, true)],
    [tr("deviceVersion"), deviceVersionLabel(device.version)],
    [tr("deviceGpu"), device.gpu],
    [tr("deviceDisplay"), display],
    [tr("deviceCodecs"), device.codecs],
    [tr("deviceMac"), device.mac_address],
    [tr("deviceGroup"), device.group_name],
    [tr("notes"), device.notes],
  ];
  return (
    <Dialog.Root open onOpenChange={open => { if (!open) onClose(); }}>
      <DeviceDialogContent>
        <Dialog.Title className="section-title">{tr("deviceDetails")}</Dialog.Title>
        <Dialog.Description className="sr-only">{device.name}</Dialog.Description>
        <dl className="grid grid-cols-[auto_minmax(0,1fr)] gap-x-4 gap-y-3 text-[13px] select-text">
          {fields.map(([label, value]) => value && (
            <div key={label} className="contents">
              <dt className="text-muted-foreground">{label}</dt>
              <dd className="whitespace-pre-wrap font-medium [overflow-wrap:anywhere]">{value}</dd>
            </div>
          ))}
        </dl>
        <Button variant="secondary" className="self-end" onClick={onClose}>{tr("close")}</Button>
      </DeviceDialogContent>
    </Dialog.Root>
  );
}
