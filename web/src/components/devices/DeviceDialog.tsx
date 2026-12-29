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

export function DeviceDialogContent({ title, children, actions }: {
  title: string;
  children: ReactNode;
  actions: ReactNode;
}) {
  return (
    <Dialog.Portal>
      <Dialog.Overlay className="fixed inset-0 z-50 bg-black/50 backdrop-blur-sm animate-backdrop-enter" />
      <Dialog.Content className="fixed left-1/2 top-1/2 z-50 flex max-h-[calc(100dvh-2rem)] w-[calc(100%-2rem)] max-w-sm flex-col overflow-hidden rounded-xl border border-border bg-card shadow-xl animate-modal-enter [translate:-50%_-50%] text-card-foreground">
        <Dialog.Title className="section-title shrink-0 px-5 pt-4 pb-2">{title}</Dialog.Title>
        <div className="flex min-h-0 flex-col gap-4 overflow-y-auto overscroll-contain px-5 py-2 [&>*]:shrink-0">
          {children}
        </div>
        <div className="flex shrink-0 flex-wrap justify-end gap-2 border-t border-border px-5 py-3">
          {actions}
        </div>
      </Dialog.Content>
    </Dialog.Portal>
  );
}

export function DeviceDetailsDialog({ device, onClose }: { device: Device; onClose: () => void }) {
  const display = [device.resolution, device.refresh_rate > 0 && `${device.refresh_rate} Hz`].filter(Boolean).join(" · ");
  const toolStatus = (allowed?: boolean) => device.online && typeof allowed === "boolean" ? tr(allowed ? "on" : "off") : undefined;
  const fields = [
    [tr("deviceName"), device.name],
    [tr("deviceId"), device.id],
    [tr("deviceSystem"), formatOsName(device.os, true)],
    [tr("deviceVersion"), deviceVersionLabel(device.version)],
    [tr("fileManager"), toolStatus(device.files_available)],
    [tr("remoteTerminal"), toolStatus(device.terminal_available)],
    [tr("deviceGpu"), device.gpu],
    [tr("deviceDisplay"), display],
    [tr("deviceCodecs"), device.codecs],
    [tr("deviceMac"), device.mac_address],
    [tr("deviceGroup"), device.group_name],
    [tr("notes"), device.notes],
  ];
  return (
    <Dialog.Root open onOpenChange={open => { if (!open) onClose(); }}>
      <DeviceDialogContent title={tr("deviceDetails")} actions={
        <Button variant="secondary" onClick={onClose}>{tr("close")}</Button>
      }>
        <Dialog.Description className="sr-only">{device.name}</Dialog.Description>
        <dl className="grid grid-cols-[auto_minmax(0,1fr)] gap-x-4 gap-y-3 text-[13px] select-text">
          {fields.map(([label, value]) => value && (
            <div key={label} className="contents">
              <dt className="whitespace-nowrap text-muted-foreground">{label}</dt>
              <dd className="whitespace-pre-wrap font-medium [overflow-wrap:anywhere]">{value}</dd>
            </div>
          ))}
        </dl>
      </DeviceDialogContent>
    </Dialog.Root>
  );
}
