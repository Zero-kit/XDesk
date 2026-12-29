import { useEffect, useSyncExternalStore } from "react";
import { LanguageSelect } from "../i18n/LanguageSelect";
import { languageSnapshot, subscribeLanguage, tr } from "../i18n";
import { applyTheme, getSavedTheme } from "../lib/theme";
import { XDeskLogo } from "../components/XDeskLogo";
import { AvailableInstallers, CopyValue, detectedSystem, InstallOptions, installOrigin } from "../components/devices/InstallOptions";

// This public page does not restore a controller session or trust URL parameters.
export default function InstallPage() {
  useSyncExternalStore(subscribeLanguage, languageSnapshot);
  const origin = installOrigin(window.location.origin);
  useEffect(() => { applyTheme(getSavedTheme(), false); }, []);
  return <main className="mx-auto flex min-h-dvh max-w-xl flex-col justify-center gap-6 p-4 sm:p-8">
    <header className="flex items-center gap-2">
      <XDeskLogo /><h1 className="mr-auto text-xl font-semibold">{tr("installTitle")}</h1>
      <LanguageSelect />
    </header>
    {!origin ? <p role="alert">{tr("installRequiresAddress")}</p>
      : <section className="flex flex-col gap-4 rounded-xl border border-border bg-card p-5 sm:p-7">
        <AvailableInstallers publicOrigin={origin}>{catalog => <>
          {!detectedSystem() && <div className="space-y-2 border-b border-border pb-5">
            <p className="text-sm">{tr("installForward")}</p>
            <CopyValue value={origin + "/#install"} label="copyInstallLink" />
          </div>}
          <h2 className="text-base font-medium">{tr("installStep")}</h2>
          <InstallOptions catalog={catalog} origin={origin} />
          <div className="space-y-3 border-t border-border pt-5">
            <h2 className="text-base font-medium">{tr("installAccess")}</h2>
            <p className="secondary-text">{tr("installPaste")}</p>
            <CopyValue value={origin} label="setupCopyDeviceAddress" />
          </div>
          <p className="secondary-text">{tr("hostFirstStep")}</p>
        </>}</AvailableInstallers>
      </section>}
    <a className="self-start text-sm text-muted-foreground hover:underline" href="/">{tr("installReturn")}</a>
  </main>;
}
