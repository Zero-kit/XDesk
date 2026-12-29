import { useEffect, useState } from "react";
import { Check, Copy } from "lucide-react";
import { tr } from "../i18n";
import { copyText } from "../lib/copyText";
import { Button } from "./ui";

// Break 256-bit values on byte boundaries. The clipboard always receives the
// original, unformatted value, including the original case.
export function Digest({ value, label = "SHA-256" }: { value: string; label?: string }) {
  const [result, setResult] = useState<"copied" | "copyPermissionError">();
  useEffect(() => {
    if (!result) return;
    const timer = window.setTimeout(() => setResult(undefined), 2500);
    return () => window.clearTimeout(timer);
  }, [result]);
  const copy = async () => {
    try {
      await copyText(value);
      setResult("copied");
    } catch {
      setResult("copyPermissionError");
    }
  };
  const action = tr("copyDigest", label);
  return (
    <div className="min-w-0 rounded-md border border-border bg-card px-2.5 pb-2 pt-1 text-card-foreground">
      <div className="flex min-h-7 items-center justify-between gap-2 text-[11px] font-medium text-muted-foreground">
        <span>{label}</span>
        <Button type="button" variant="ghost" size="xs" aria-label={action} data-tip={action}
          onClick={() => void copy()} className="-mr-1 h-7 px-1.5">
          {result === "copied" ? <><Check aria-hidden className="size-3.5 text-emerald-text" /><span role="status" className="text-emerald-text">{tr("copied")}</span></>
            : <Copy aria-hidden className="size-3.5" />}
        </Button>
      </div>
      <div className="font-mono text-xs [container-type:inline-size]">
        <code dir="ltr" className="digest-grid grid max-w-[40ch] select-all gap-x-2 gap-y-0.5 tabular-nums">
          {value.match(/.{1,8}/g)?.map((chunk, index) => <span key={index}>{chunk}</span>)}
        </code>
      </div>
      {result === "copyPermissionError" && <p role="alert" className="mt-1 text-xs text-error-text">{tr(result)}</p>}
    </div>
  );
}
