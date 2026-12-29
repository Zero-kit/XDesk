import { type ReactNode, useState } from "react";
import { QRCodeSVG } from "qrcode.react";
import * as Dialog from "@radix-ui/react-dialog";
import { ArrowRight, ChevronDown, Laptop, Monitor, Plus, QrCode, X } from "lucide-react";
import { tr } from "../../i18n";
import { getServerBaseUrl } from "../../lib/platform";
import { XDeskLogo } from "../XDeskLogo";
import { ServerAddress } from "../auth/ServerAddress";
import { Button, Input } from "../ui";
import { AvailableInstallers, CopyValue, InstallOptions, installOrigin } from "./InstallOptions";

function ShareInstall({ address, serverVersion, children }: {
  address: string;
  serverVersion?: string;
  children: ReactNode;
}) {
  const [draft, setDraft] = useState("");
  const known = installOrigin(address);
  const origin = known || installOrigin(draft);
  const link = origin && origin + "/#install";
  return <Dialog.Root>
    <Dialog.Trigger asChild>{children}</Dialog.Trigger>
    <Dialog.Portal>
      <Dialog.Overlay className="fixed inset-0 z-50 bg-black/40 backdrop-blur-sm animate-backdrop-enter" />
      <Dialog.Content className="fixed left-1/2 top-1/2 z-50 flex max-h-[calc(100dvh-2rem)] w-[calc(100%-2rem)] max-w-lg [translate:-50%_-50%] flex-col gap-4 overflow-y-auto rounded-xl border border-border bg-card p-5 text-card-foreground shadow-xl sm:p-6">
        <div className="flex items-center justify-between gap-3">
          <Dialog.Title className="text-lg font-semibold">{tr("installTitle")}</Dialog.Title>
          <Dialog.Close asChild>
            <Button variant="ghost" className="size-8 px-0" aria-label={tr("close")} data-tip={tr("close")}><X className="size-4" /></Button>
          </Dialog.Close>
        </div>
        <Dialog.Description className="text-sm leading-relaxed text-muted-foreground">{tr("installLinkHelp")}</Dialog.Description>
        {!known && <label className="flex flex-col gap-2 text-xs">
          {tr("setupDeviceAddress")}
          <Input inputMode="url" autoComplete="off" value={draft} onChange={event => setDraft(event.target.value)} placeholder="https://desk.example.com" />
          <span className="text-muted-foreground">{tr("installRequiresAddress")}</span>
        </label>}
        {link && origin && <AvailableInstallers expected={serverVersion}>{catalog => <>
          {origin !== getServerBaseUrl() && <p className="secondary-text">{tr("installVerifyAddress")}</p>}
          <div className="flex flex-col items-center gap-4 rounded-lg bg-muted p-4 sm:flex-row">
            <QRCodeSVG size={144} level="M" marginSize={4} value={link} aria-label={tr("installQR")} role="img" className="shrink-0 rounded-md" />
            <CopyValue key={link} value={link} label="copyInstallLink" />
          </div>
          <details className="border-t border-border pt-4 text-sm">
            <summary className="cursor-pointer">{tr("installDirect")}</summary>
            <div className="mt-4"><InstallOptions catalog={catalog} origin={origin} /></div>
          </details>
        </>}</AvailableInstallers>}
      </Dialog.Content>
    </Dialog.Portal>
  </Dialog.Root>;
}

function ConnectionHelp({ address }: { address: string }) {
  return <details className="group mx-auto w-full max-w-md text-left">
    <summary className="mx-auto flex w-fit cursor-pointer list-none items-center gap-1 text-[13px] text-muted-foreground hover:text-foreground [&::-webkit-details-marker]:hidden">
      {tr("firstHelp")}
      <ChevronDown className="size-4 group-open:rotate-180" aria-hidden />
    </summary>
    <div className="mt-4 space-y-4 rounded-lg border border-border bg-card p-4">
      <ServerAddress serverUrl={address} />
      <p className="secondary-text">{tr("hostFirstStep")}</p>
      <details className="border-t border-border pt-3">
        <summary className="cursor-pointer text-sm font-medium">{tr("mutualControlSteps")}</summary>
        <ol className="mt-3 list-decimal space-y-2 pl-5 text-sm leading-relaxed text-muted-foreground">
          <li>{tr("mutualControlRoles")}</li>
          <li>{tr("mutualControlConnect")}</li>
        </ol>
      </details>
    </div>
  </details>;
}

export function FirstDevice({ serverVersion, setupAddress, joined, children }: {
  serverVersion?: string;
  setupAddress?: string;
  joined?: "controller" | "permissions" | "waiting" | "ready";
  children?: ReactNode;
}) {
  const address = setupAddress || getServerBaseUrl();
  if (!joined) return <section className="mx-auto flex w-full max-w-xl flex-col items-center py-8 text-center sm:py-14">
    <div className="mb-6 flex items-center gap-2 text-secondary-foreground" aria-hidden>
      <Laptop className="size-10" strokeWidth={1.4} />
      <span className="w-4 border-t border-dashed border-border-strong" />
      <XDeskLogo className="size-12" />
      <span className="w-4 border-t border-dashed border-border-strong" />
      <Monitor className="size-10" strokeWidth={1.4} />
    </div>
    <h1 className="text-2xl font-semibold tracking-tight sm:text-3xl">{tr("firstWelcome")}</h1>
    <p className="mt-3 max-w-md text-sm leading-relaxed text-muted-foreground sm:text-base">{tr("firstIntro")}</p>
    <ShareInstall address={address} serverVersion={serverVersion}>
      <Button variant="primary" size="md" className="mt-7 h-auto max-w-full gap-2 whitespace-normal rounded-lg px-5 py-3 text-sm">
        {tr("installOnAnother")}<ArrowRight className="size-4 shrink-0" aria-hidden />
      </Button>
    </ShareInstall>
    <p className="mt-3 flex items-center gap-1.5 text-xs text-muted-foreground"><QrCode className="size-4 shrink-0" aria-hidden />{tr("installLinkHint")}</p>
    <ol className="my-8 grid w-fit max-w-full gap-4 text-left sm:my-10 sm:grid-cols-3 sm:gap-6 sm:text-center">
      {(["installStep", "installSignIn", "installConnect"] as const).map((step, index) =>
        <li key={step} className="flex items-center gap-2.5 text-[13px] font-medium sm:flex-col">
          <span className="grid size-6 shrink-0 place-items-center rounded-full border border-border bg-card text-xs text-muted-foreground">{index + 1}</span>
          {tr(step)}
        </li>)}
    </ol>
    <ConnectionHelp address={address} />
  </section>;
  return <section className="rounded-xl border border-border bg-card p-5 sm:p-7">
    <div className="mx-auto flex max-w-xl flex-col gap-5">
      <div className="flex flex-wrap items-center gap-3">
        <XDeskLogo className="size-10" />
        <div className="min-w-0 flex-1">
          <h2 role="status" className="section-title">{tr("localDeviceJoined")}</h2>
          <p className="secondary-text mt-1">{tr(joined === "controller" ? "controllerJoined"
            : joined === "permissions" ? "connectAfterApproval"
            : joined === "waiting" ? "waitingForHost" : "connectToThisHost")}</p>
        </div>
      </div>
      {children}
      <ShareInstall address={address} serverVersion={serverVersion}>
        <Button variant={joined === "controller" ? "primary" : "secondary"} size="md" className="self-start">
          <Plus className="size-4" aria-hidden />{tr("addAnotherDevice")}
        </Button>
      </ShareInstall>
      <ConnectionHelp address={address} />
    </div>
  </section>;
}
