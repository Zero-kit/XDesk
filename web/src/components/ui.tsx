import { tr } from "../i18n/index.ts";
import React from "react";
import { twMerge as cn } from "tailwind-merge";
import { Minus, Square, X } from "lucide-react";
import { invokeTauri, localPlatform, isTauriRuntime } from "../lib/platform";

export function Card({
  children,
  className = "",
}: {
  children: React.ReactNode;
  className?: string;
}) {
  return (
    <section
      className={cn(
        "bg-light-surface dark:bg-dark-surface border border-light-border dark:border-dark-border rounded-lg p-4 sm:p-5 shadow-sm",
        className,
      )}
    >
      {children}
    </section>
  );
}

const fieldClass = "h-9 min-w-0 rounded-md border border-light-border dark:border-dark-border bg-light-surface dark:bg-dark-surface px-3 py-1.5 text-[13px] text-light-on-surface dark:text-dark-on-surface placeholder:text-light-muted-text dark:placeholder:text-dark-muted-text transition-colors hover:border-light-border-strong dark:hover:border-dark-border-strong focus:outline-none disabled:cursor-not-allowed disabled:opacity-50";

export function Select({ className = "", ...props }: React.SelectHTMLAttributes<HTMLSelectElement>) {
  return <select className={cn(fieldClass, className)} {...props} />;
}

export const Input = React.forwardRef<
  HTMLInputElement,
  React.InputHTMLAttributes<HTMLInputElement>
>(function Input({ className = "", ...props }, ref) {
  return (
    <input
      ref={ref}
      className={cn(fieldClass, "w-full", className)}
      {...props}
    />
  );
});

export function DropdownMenuContent({
  children,
  menuRef,
  style,
  className = "",
}: {
  children: React.ReactNode;
  menuRef?: React.RefObject<HTMLDivElement>;
  style?: React.CSSProperties;
  className?: string;
}) {
  return (
    <div
      ref={menuRef}
      role="menu"
      style={style}
      onClick={(e) => e.stopPropagation()}
      onMouseDown={(e) => e.stopPropagation()}
      onMouseUp={(e) => e.stopPropagation()}
      onMouseMove={(e) => e.stopPropagation()}
      onWheel={(e) => e.stopPropagation()}
      className={cn(
        "z-30 min-w-[160px] p-1 rounded-md bg-light-surface/95 dark:bg-dark-surface/95 backdrop-blur-md border border-light-border dark:border-dark-border shadow-md pointer-events-auto cursor-default animate-modal-enter",
        className,
      )}
    >
      {children}
    </div>
  );
}

export function DropdownMenuItem({
  children,
  onClick,
  danger = false,
  checked,
  tabIndex,
  active = false,
  className = "",
}: {
  children: React.ReactNode;
  onClick: () => void;
  danger?: boolean;
  checked?: boolean;
  tabIndex?: number;
  active?: boolean;
  className?: string;
}) {
  return (
    <button
      type="button"
      role={checked === undefined ? "menuitem" : "menuitemradio"}
      aria-checked={checked}
      tabIndex={tabIndex ?? (checked === undefined ? undefined : -1)}
      onClick={onClick}
      className={cn(
        "w-full px-2 py-1.5 rounded-sm flex items-center justify-between gap-3 text-left text-[12px] transition-colors",
        danger
          ? "text-error-text dark:text-hud-danger hover:bg-error-surface dark:hover:bg-hud-danger-bg font-medium"
          : active
            ? "bg-light-surface-subtle dark:bg-dark-surface-subtle text-light-on-surface dark:text-dark-on-surface font-medium"
            : "text-light-on-surface dark:text-dark-on-surface hover:bg-light-surface-subtle dark:hover:bg-dark-surface-subtle",
        className,
      )}
    >
      {children}
    </button>
  );
}

export function DropdownMenuSeparator() {
  return <div className="-mx-1 my-1 h-px bg-light-border dark:bg-dark-border" />;
}

export function WindowControls({ className = "", onClose }: { className?: string; onClose?: () => void }) {
  const isWinDesktop = isTauriRuntime() && localPlatform() === "windows";
  if (!isWinDesktop) return null;

  return (
    <div className={`inline-flex items-center gap-0.5 ml-1 pl-2 border-l border-light-border dark:border-dark-border ${className}`}>
      <button
        type="button"
        aria-label={tr("minimize")} data-tip={tr("minimize")}
        onClick={() => void invokeTauri("window_minimize")}
        className="w-7 h-7 rounded-sm flex items-center justify-center text-light-muted-text dark:text-dark-muted-text hover:bg-light-surface-subtle dark:hover:bg-dark-surface-subtle hover:text-light-on-surface dark:hover:text-dark-on-surface transition-colors"
      >
        <Minus className="w-3.5 h-3.5" />
      </button>
      <button
        type="button"
        aria-label={tr("maximizeOrRestore")} data-tip={tr("maximizeOrRestore")}
        onClick={() => void invokeTauri("window_toggle_maximize")}
        className="w-7 h-7 rounded-sm flex items-center justify-center text-light-muted-text dark:text-dark-muted-text hover:bg-light-surface-subtle dark:hover:bg-dark-surface-subtle hover:text-light-on-surface dark:hover:text-dark-on-surface transition-colors"
      >
        <Square className="w-3 h-3" />
      </button>
      <button
        type="button"
        aria-label={tr("closeWindow")} data-tip={tr("closeWindow")}
        onClick={onClose ?? (() => void invokeTauri("window_close"))}
        className="w-7 h-7 rounded-sm flex items-center justify-center text-light-muted-text dark:text-dark-muted-text hover:bg-error hover:text-white transition-colors"
      >
        <X className="w-3.5 h-3.5" />
      </button>
    </div>
  );
}

export function Switch({
  checked,
  onChange,
  label,
}: {
  checked: boolean;
  onChange: (next: boolean) => void;
  label?: string;
}) {
  return (
    <button
      type="button"
      role="switch"
      aria-checked={checked}
      aria-label={label}
      onClick={() => onChange(!checked)}
      className={`relative inline-flex h-5 w-9 shrink-0 cursor-pointer rounded-full border-2 border-transparent transition-colors duration-150 ${
        checked
          ? "bg-light-primary dark:bg-dark-primary"
          : "bg-light-border-strong dark:bg-dark-border-strong"
      }`}
    >
      <span
        className={`pointer-events-none inline-block h-4 w-4 rounded-full shadow-sm transition-transform duration-150 ${
          checked
            ? "translate-x-4 bg-light-on-primary dark:bg-dark-on-primary"
            : "translate-x-0 bg-light-surface dark:bg-dark-muted-text"
        }`}
      />
    </button>
  );
}

interface SegmentOption<T extends string | number> {
  value: T;
  label: React.ReactNode;
  tip?: string;
  action?: React.ReactNode;
  onContextMenu?: React.MouseEventHandler<HTMLButtonElement>;
  mono?: boolean;
  disabled?: boolean;
}

export function SegmentedControl<T extends string | number>({
  value,
  options,
  onChange,
  ariaLabel,
  scrollable = false,
}: {
  value: T | null;
  options: SegmentOption<T>[];
  onChange: (next: T) => void;
  ariaLabel: string;
  scrollable?: boolean;
}) {
  const track = React.useRef<HTMLDivElement>(null);
  React.useLayoutEffect(() => {
    if (!scrollable) return;
    track.current?.querySelector('[aria-selected="true"]')?.scrollIntoView({ block: "nearest", inline: "nearest" });
  }, [scrollable, value]);
  return (
    <div
      ref={track}
      role="tablist"
      aria-label={ariaLabel}
      className={cn("inline-flex flex-wrap items-center p-0.5 rounded-md bg-light-surface-subtle dark:bg-dark-surface-subtle border border-light-border dark:border-dark-border gap-0.5",
        scrollable && "min-w-0 flex-nowrap overflow-x-auto [scrollbar-width:none] [&::-webkit-scrollbar]:hidden")}
    >
      {options.map((opt) => {
        const active = opt.value === value;
        const button = (
          <button
            key={String(opt.value)}
            role="tab"
            aria-selected={active}
            data-tip={opt.tip}
            onContextMenu={opt.onContextMenu}
            tabIndex={scrollable && value != null && !active ? -1 : undefined}
            onKeyUp={scrollable ? (event) => {
              if (["ArrowLeft", "ArrowRight", "Home", "End"].includes(event.key)) event.stopPropagation();
            } : undefined}
            onKeyDown={scrollable ? (event) => {
              const keys = ["ArrowLeft", "ArrowRight", "Home", "End"];
              if (!keys.includes(event.key)) return;
              event.preventDefault();
              event.stopPropagation();
              const tabs = Array.from(track.current!.querySelectorAll<HTMLButtonElement>('[role="tab"]:enabled'));
              const delta = event.key === "ArrowLeft" ? -1 : 1;
              const i = (tabs.indexOf(event.currentTarget) + delta + tabs.length) % tabs.length;
              const next = tabs[event.key === "Home" ? 0 : event.key === "End" ? tabs.length - 1 : i];
              next.focus();
              next.click();
            } : undefined}
            disabled={opt.disabled}
            type="button"
            onClick={() => !opt.disabled && onChange(opt.value)}
            className={`shrink-0 px-2.5 py-1 rounded-sm text-[12px] font-medium transition-colors duration-150 ${
              opt.mono ? "font-mono tabular-nums text-[12px]" : ""
            } ${
              opt.disabled
                ? "text-light-muted-text dark:text-dark-muted-text opacity-45 cursor-not-allowed"
                : active
                  ? "bg-light-surface dark:bg-dark-surface text-light-on-surface dark:text-dark-on-surface shadow-sm"
                  : "text-light-on-surface-subtle dark:text-dark-muted-text hover:text-light-on-surface dark:hover:text-dark-on-surface"
            }`}
          >
            {opt.label}
          </button>
        );
        return opt.action ? (
          <div key={String(opt.value)} role="presentation" className="group/tab flex shrink-0 items-center">
            {button}{opt.action}
          </div>
        ) : button;
      })}
    </div>
  );
}

export function SettingRow({
  title,
  description,
  control,
  wideControl = false,
}: {
  title: string;
  description?: string;
  control: React.ReactNode;
  wideControl?: boolean;
}) {
  return (
    <div
      className={`py-4 flex flex-col ${
        wideControl ? "lg:flex-row lg:items-center" : "sm:flex-row sm:items-center"
      } justify-between gap-3 sm:gap-5`}
    >
      <div className="flex flex-col gap-1 min-w-0 flex-1 [overflow-wrap:anywhere]">
        <span className="text-[14px] font-medium text-light-on-surface dark:text-dark-on-surface">
          {title}
        </span>
        {description && (
          <span className="text-[13px] text-light-muted-text dark:text-dark-muted-text leading-relaxed [text-spacing-trim:space-all]">
            {description}
          </span>
        )}
      </div>
      <div className="shrink-0">{control}</div>
    </div>
  );
}

type ButtonVariant = "primary" | "secondary" | "ghost" | "danger";
type ButtonSize = "xs" | "sm" | "md";

interface ButtonProps extends React.ButtonHTMLAttributes<HTMLButtonElement> {
  variant?: ButtonVariant;
  size?: ButtonSize;
}

const BUTTON_VARIANT_CLASS: Record<ButtonVariant, string> = {
  primary:
    "bg-light-primary text-light-on-primary dark:bg-dark-primary dark:text-dark-on-primary border border-transparent hover:opacity-90 shadow-sm",
  secondary:
    "bg-light-surface dark:bg-dark-surface text-light-on-surface dark:text-dark-on-surface border border-light-border dark:border-dark-border hover:bg-light-surface-subtle dark:hover:bg-dark-surface-subtle",
  ghost:
    "bg-transparent text-light-muted-text dark:text-dark-muted-text border border-transparent hover:bg-light-surface-subtle dark:hover:bg-dark-surface-subtle hover:text-light-on-surface dark:hover:text-dark-on-surface",
  danger:
    "bg-error-surface dark:bg-hud-danger-bg text-error-text dark:text-hud-danger border border-error-border dark:border-hud-danger/30 hover:opacity-90",
};

const BUTTON_SIZE_CLASS: Record<ButtonSize, string> = {
  xs: "h-7 px-2 rounded-sm text-[11px] gap-1",
  sm: "h-8 px-3 rounded-md text-[12px] gap-1.5",
  md: "h-9 px-4 rounded-md text-[13px] gap-1.5",
};

export function Button({
  variant = "secondary",
  size = "sm",
  type = "button",
  className = "",
  ...props
}: ButtonProps) {
  return (
    <button
      type={type}
      className={cn(
        "ui-button inline-flex shrink-0 whitespace-nowrap items-center justify-center font-medium transition-all duration-150 active:scale-[0.98] disabled:opacity-50 disabled:cursor-not-allowed disabled:active:scale-100",
        BUTTON_VARIANT_CLASS[variant], BUTTON_SIZE_CLASS[size], className,
      )}
      {...props}
    />
  );
}

interface ConfirmDialogProps {
  open: boolean;
  title: string;
  description?: string;
  confirmLabel?: string;
  cancelLabel?: string;
  danger?: boolean;
  confirmOnEnter?: boolean;
  onConfirm: () => void;
  onCancel: () => void;
}

export function ConfirmDialog({
  open,
  title,
  description,
  confirmLabel = tr("confirm"),
  cancelLabel = tr("cancel"),
  danger = false,
  confirmOnEnter = false,
  onConfirm,
  onCancel,
}: ConfirmDialogProps) {
  const [ready, setReady] = React.useState(false);
  const dialogRef = React.useRef<HTMLDivElement>(null);
  React.useEffect(() => {
    if (!open || !confirmOnEnter) return;
    const previous = document.activeElement;
    dialogRef.current?.querySelector("button")?.focus();
    return () => { if (previous instanceof HTMLElement) previous.focus(); };
  }, [open, confirmOnEnter]);
  React.useEffect(() => {
    if (!open || !danger) return;
    const timer = window.setTimeout(() => setReady(true), 350);
    return () => { window.clearTimeout(timer); setReady(false); };
  }, [open, danger, title]);
  React.useEffect(() => {
    if (!open) return;
    const onKey = (e: KeyboardEvent) => {
      if (e.key === "Escape" || (confirmOnEnter && e.key === "Enter")) {
        if (confirmOnEnter) {
          e.preventDefault();
          e.stopImmediatePropagation();
        }
        if (e.key === "Escape") onCancel();
        else if ((!danger || ready) && !e.repeat) onConfirm();
      }
    };
    window.addEventListener("keydown", onKey, confirmOnEnter);
    return () => window.removeEventListener("keydown", onKey, confirmOnEnter);
  }, [open, onCancel, onConfirm, confirmOnEnter, danger, ready]);

  if (!open) return null;
  return (
    <div
      className="fixed inset-0 z-50 pointer-events-auto bg-black/50 backdrop-blur-sm flex items-center justify-center p-4 cursor-default animate-backdrop-enter"
      onClick={(e) => {
        e.stopPropagation();
        onCancel();
      }}
      onMouseDown={(e) => e.stopPropagation()}
      onMouseUp={(e) => e.stopPropagation()}
    >
      <div
        ref={dialogRef}
        role="dialog"
        aria-modal="true"
        aria-label={title}
        onKeyDown={confirmOnEnter ? e => e.stopPropagation() : undefined}
        className="w-full max-w-sm bg-light-surface dark:bg-dark-surface border border-light-border dark:border-dark-border rounded-lg shadow-xl p-6 flex flex-col gap-4 animate-modal-enter"
        onClick={(e) => e.stopPropagation()}
      >
        <div className="flex flex-col gap-1.5">
          <h3 className="text-[15px] font-semibold text-light-on-surface dark:text-dark-on-surface">
            {title}
          </h3>
          {description && (
            <p className="text-[13px] text-light-muted-text dark:text-dark-muted-text leading-relaxed">
              {description}
            </p>
          )}
        </div>
        <div className="flex items-center justify-end gap-2">
          <Button variant="secondary" size="sm" onClick={onCancel}>
            {cancelLabel}
          </Button>
          <Button variant={danger ? "danger" : "primary"} size="sm" disabled={danger && !ready} onClick={onConfirm}>
            {confirmLabel}
          </Button>
        </div>
      </div>
    </div>
  );
}
