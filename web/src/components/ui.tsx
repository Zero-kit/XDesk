import { tr } from "../i18n/index.ts";
import React from "react";
import { clsx, type ClassValue } from "clsx";
import { twMerge } from "tailwind-merge";
import { cva } from "class-variance-authority";
import * as SelectPrimitive from "@radix-ui/react-select";
import * as SwitchPrimitive from "@radix-ui/react-switch";
import * as CheckboxPrimitive from "@radix-ui/react-checkbox";
import * as DialogPrimitive from "@radix-ui/react-dialog";
import { Check, ChevronDown, ChevronRight, Minus, Square, X } from "lucide-react";
import { invokeTauri, localPlatform, isTauriRuntime } from "../lib/platform";

export function cn(...inputs: ClassValue[]) {
  return twMerge(clsx(inputs));
}

const badgeTones = {
  neutral: "border-light-border bg-light-surface-subtle text-light-muted-text dark:border-dark-border dark:bg-dark-surface-subtle dark:text-dark-muted-text",
  success: "border-emerald-border bg-emerald-surface text-emerald-text dark:border-online/30 dark:bg-online/15 dark:text-online",
  warning: "border-warning-border bg-warning-surface text-warning-text dark:border-warning/30 dark:bg-warning/15 dark:text-warning",
  danger: "border-error-border bg-error-surface text-error-text dark:border-hud-danger/30 dark:bg-hud-danger-bg dark:text-hud-danger",
};

export function Badge({ tone = "neutral", className, ...props }: React.ComponentProps<"span"> & {
  tone?: keyof typeof badgeTones;
}) {
  return <span {...props} className={cn("inline-flex items-center rounded-full border px-2 py-0.5 text-[11px] font-medium", badgeTones[tone], className)} />;
}

export function ProgressBar({ value, label, className }: {
  value: number;
  label: string;
  className?: string;
}) {
  const percent = Number.isFinite(value) ? Math.max(0, Math.min(100, value)) : 0;
  return (
    <div role="progressbar" aria-label={label} aria-valuenow={percent}
      className={cn("h-1.5 w-full overflow-hidden rounded-full bg-light-surface-subtle dark:bg-dark-surface-subtle", className)}>
      <div className="h-full rounded-full bg-light-primary transition-[width] motion-reduce:transition-none dark:bg-dark-primary"
        style={{ width: percent + "%" }} />
    </div>
  );
}

export function DisclosureRow({ children, className }: React.ComponentProps<"summary">) {
  return (
    <summary className={cn(
      "-mx-2 flex cursor-pointer select-none list-none items-center justify-between gap-2 rounded-md px-2 py-1.5 hover:bg-light-surface-subtle dark:hover:bg-dark-surface-subtle [&::-webkit-details-marker]:hidden [details[open]>&>svg]:rotate-90",
      className,
    )}>
      <span className="flex min-w-0 flex-1 flex-wrap items-center gap-1.5">{children}</span>
      <ChevronRight aria-hidden className="size-4 shrink-0 text-light-muted-text motion-safe:transition-transform dark:text-dark-muted-text" />
    </summary>
  );
}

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
        "bg-light-surface dark:bg-dark-surface border border-light-border dark:border-dark-border rounded-xl p-4 sm:p-5 shadow-sm",
        className,
      )}
    >
      {children}
    </section>
  );
}

const fieldClass = "h-9 min-w-0 rounded-md border border-light-border dark:border-dark-border bg-light-surface dark:bg-dark-surface px-3 py-1.5 text-[13px] text-light-on-surface dark:text-dark-on-surface placeholder:text-light-muted-text dark:placeholder:text-dark-muted-text transition-colors hover:border-light-border-strong dark:hover:border-dark-border-strong focus:outline-none disabled:cursor-not-allowed disabled:opacity-50";

export const StreamOverlayContext = React.createContext(false);

function useFullscreenContainer() {
  const [container, setContainer] = React.useState<HTMLElement | undefined>();
  React.useEffect(() => {
    const update = () => setContainer(document.fullscreenElement instanceof HTMLElement ? document.fullscreenElement : undefined);
    update();
    document.addEventListener("fullscreenchange", update);
    return () => document.removeEventListener("fullscreenchange", update);
  }, []);
  return container;
}

const EMPTY_SELECT_VALUE = "__xdesk_empty__";

export interface SelectOption {
  value: string;
  label: string;
}

export function Select({
  value,
  onValueChange,
  options,
  className = "",
  disabled,
  placeholder,
  "aria-label": ariaLabel,
  "data-tip": dataTip,
}: {
  value: string;
  onValueChange: (value: string) => void;
  options: SelectOption[];
  className?: string;
  disabled?: boolean;
  placeholder?: string;
  "aria-label"?: string;
  "data-tip"?: string;
}) {
  const container = useFullscreenContainer();
  const streamOverlay = React.useContext(StreamOverlayContext);
  const mappedValue = value === "" ? EMPTY_SELECT_VALUE : value;
  return (
    <SelectPrimitive.Root
      value={mappedValue}
      onValueChange={(next) => onValueChange(next === EMPTY_SELECT_VALUE ? "" : next)}
      disabled={disabled}
    >
      <SelectPrimitive.Trigger
        aria-label={ariaLabel}
        data-tip={dataTip}
        className={cn(
          fieldClass,
          "inline-flex items-center justify-between gap-2 overflow-hidden whitespace-nowrap [&>span]:truncate",
          className,
        )}
      >
        <SelectPrimitive.Value placeholder={placeholder} />
        <SelectPrimitive.Icon asChild>
          <ChevronDown className="h-3.5 w-3.5 shrink-0 opacity-60" />
        </SelectPrimitive.Icon>
      </SelectPrimitive.Trigger>
      <SelectPrimitive.Portal container={container}>
        <div
          className={streamOverlay ? "dark" : undefined}
          data-stream-local-input
          onClick={(e) => e.stopPropagation()}
          onMouseDown={(e) => e.stopPropagation()}
          onMouseUp={(e) => e.stopPropagation()}
          onTouchStart={(e) => e.stopPropagation()}
          onTouchMove={(e) => e.stopPropagation()}
          onTouchEnd={(e) => e.stopPropagation()}
          onTouchCancel={(e) => e.stopPropagation()}
        >
        <SelectPrimitive.Content
          position="popper"
          sideOffset={4}
          className="z-[120] max-h-60 min-w-[var(--radix-select-trigger-width)] overflow-hidden rounded-md border border-light-border dark:border-dark-border bg-light-surface dark:bg-dark-surface text-light-on-surface dark:text-dark-on-surface shadow-md animate-modal-enter"
        >
          <SelectPrimitive.Viewport className="p-1">
            {options.map((opt) => (
              <SelectPrimitive.Item
                key={opt.value === "" ? EMPTY_SELECT_VALUE : opt.value}
                value={opt.value === "" ? EMPTY_SELECT_VALUE : opt.value}
                className="relative flex w-full cursor-pointer select-none items-center justify-between gap-2 rounded-sm px-2 py-1.5 text-[12px] outline-none data-[highlighted]:bg-light-surface-subtle dark:data-[highlighted]:bg-dark-surface-subtle data-[disabled]:pointer-events-none data-[disabled]:opacity-50"
              >
                <SelectPrimitive.ItemText>{opt.label}</SelectPrimitive.ItemText>
                <SelectPrimitive.ItemIndicator>
                  <Check className="h-3.5 w-3.5 shrink-0 opacity-75" />
                </SelectPrimitive.ItemIndicator>
              </SelectPrimitive.Item>
            ))}
          </SelectPrimitive.Viewport>
        </SelectPrimitive.Content>
        </div>
      </SelectPrimitive.Portal>
    </SelectPrimitive.Root>
  );
}

export function Checkbox({
  checked,
  disabled,
  onCheckedChange,
  className = "",
  "aria-label": ariaLabel,
}: {
  checked: boolean;
  disabled?: boolean;
  onCheckedChange: (checked: boolean) => void;
  className?: string;
  "aria-label"?: string;
}) {
  return (
    <CheckboxPrimitive.Root
      checked={checked}
      disabled={disabled}
      aria-label={ariaLabel}
      onCheckedChange={(next) => onCheckedChange(next === true)}
      className={cn(
        "peer inline-flex h-4 w-4 shrink-0 items-center justify-center rounded-[4px] border border-light-border-strong dark:border-dark-border-strong bg-light-surface dark:bg-dark-surface text-light-on-primary dark:text-dark-on-primary transition-colors data-[state=checked]:border-light-primary data-[state=checked]:bg-light-primary dark:data-[state=checked]:border-dark-primary dark:data-[state=checked]:bg-dark-primary disabled:cursor-not-allowed disabled:opacity-50",
        className,
      )}
    >
      <CheckboxPrimitive.Indicator className="flex items-center justify-center text-current">
        <Check className="h-3 w-3 stroke-[2.5]" />
      </CheckboxPrimitive.Indicator>
    </CheckboxPrimitive.Root>
  );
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
          : active || checked === true
            ? "bg-light-surface-subtle dark:bg-dark-surface-subtle text-light-on-surface dark:text-dark-on-surface font-medium"
            : "text-light-on-surface dark:text-dark-on-surface hover:bg-light-surface-subtle dark:hover:bg-dark-surface-subtle",
        className,
      )}
    >
      {children}
      {checked === true && <Check aria-hidden className="h-3.5 w-3.5 shrink-0 opacity-75" />}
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
  disabled,
}: {
  checked: boolean;
  onChange: (next: boolean) => void;
  label?: string;
  disabled?: boolean;
}) {
  return (
    <SwitchPrimitive.Root
      disabled={disabled}
      checked={checked}
      aria-label={label}
      onCheckedChange={onChange}
      className="relative inline-flex h-5 w-9 shrink-0 cursor-pointer items-center rounded-full border-2 border-transparent transition-colors duration-150 bg-light-border-strong dark:bg-dark-border-strong data-[state=checked]:bg-light-primary dark:data-[state=checked]:bg-dark-primary"
    >
      <SwitchPrimitive.Thumb
        className="pointer-events-none inline-block h-4 w-4 rounded-full shadow-sm transition-transform duration-150 translate-x-0 bg-light-surface dark:bg-dark-muted-text data-[state=checked]:translate-x-4 data-[state=checked]:bg-light-on-primary dark:data-[state=checked]:bg-dark-on-primary"
      />
    </SwitchPrimitive.Root>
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

const useIsomorphicLayoutEffect = typeof window !== "undefined" ? React.useLayoutEffect : React.useEffect;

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
  useIsomorphicLayoutEffect(() => {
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

const buttonVariants = cva(
  "ui-button inline-flex shrink-0 whitespace-nowrap items-center justify-center font-medium transition-all duration-150 active:scale-[0.98] disabled:opacity-50 disabled:cursor-not-allowed disabled:active:scale-100",
  {
    variants: {
      variant: {
        primary:
          "bg-light-primary text-light-on-primary dark:bg-dark-primary dark:text-dark-on-primary border border-transparent hover:opacity-90 shadow-sm",
        secondary:
          "bg-light-surface dark:bg-dark-surface text-light-on-surface dark:text-dark-on-surface border border-light-border dark:border-dark-border hover:bg-light-surface-subtle dark:hover:bg-dark-surface-subtle",
        ghost:
          "bg-transparent text-light-muted-text dark:text-dark-muted-text border border-transparent hover:bg-light-surface-subtle dark:hover:bg-dark-surface-subtle hover:text-light-on-surface dark:hover:text-dark-on-surface",
        danger:
          "bg-error-surface dark:bg-hud-danger-bg text-error-text dark:text-hud-danger border border-error-border dark:border-hud-danger/30 hover:opacity-90",
      },
      size: {
        xs: "h-7 px-2 rounded-sm text-[11px] gap-1",
        sm: "h-8 px-3 rounded-md text-[12px] gap-1.5",
        md: "h-9 px-4 rounded-md text-[13px] gap-1.5",
      },
    },
    defaultVariants: {
      variant: "secondary",
      size: "sm",
    },
  },
);

export const Button = React.forwardRef<HTMLButtonElement, ButtonProps>(function Button(
  {
    variant = "secondary",
    size = "sm",
    type = "button",
    className = "",
    ...props
  },
  ref,
) {
  return (
    <button
      ref={ref}
      type={type}
      className={cn(buttonVariants({ variant, size }), className)}
      {...props}
    />
  );
});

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
  const container = useFullscreenContainer();
  const streamOverlay = React.useContext(StreamOverlayContext);
  const [ready, setReady] = React.useState(false);
  React.useEffect(() => {
    if (!open || !danger) return;
    const timer = window.setTimeout(() => setReady(true), 350);
    return () => { window.clearTimeout(timer); setReady(false); };
  }, [open, danger, title]);

  const stopBubble = (e: React.SyntheticEvent) => e.stopPropagation();

  return (
    <DialogPrimitive.Root open={open} onOpenChange={(next) => { if (!next) onCancel(); }}>
      <DialogPrimitive.Portal container={container}>
        <div className={streamOverlay ? "dark cursor-default" : undefined} data-stream-local-input>
        <DialogPrimitive.Overlay
          onClick={stopBubble}
          onMouseDown={stopBubble}
          onMouseUp={stopBubble}
          onWheel={stopBubble}
          onTouchStart={stopBubble}
          onTouchMove={stopBubble}
          onTouchEnd={stopBubble}
          onTouchCancel={stopBubble}
          className="fixed inset-0 z-50 pointer-events-auto bg-black/50 backdrop-blur-sm animate-backdrop-enter"
        />
        <DialogPrimitive.Content
          onClick={stopBubble}
          onMouseDown={stopBubble}
          onMouseUp={stopBubble}
          onWheel={stopBubble}
          onTouchStart={stopBubble}
          onTouchMove={stopBubble}
          onTouchEnd={stopBubble}
          onTouchCancel={stopBubble}
          onKeyDown={(e) => {
            e.stopPropagation();
            if (confirmOnEnter && !(e.target instanceof HTMLElement && e.target.closest("button")) && e.key === "Enter" && !e.repeat && (!danger || ready)) {
              e.preventDefault();
              onConfirm();
            }
          }}
          className="fixed left-1/2 top-1/2 z-50 w-[calc(100%-2rem)] max-w-sm [translate:-50%_-50%] pointer-events-auto bg-light-surface dark:bg-dark-surface border border-light-border dark:border-dark-border rounded-xl max-h-[calc(100dvh-2rem)] overflow-y-auto text-light-on-surface dark:text-dark-on-surface shadow-xl p-6 flex flex-col gap-4 cursor-default animate-modal-enter focus:outline-none"
        >
          <div className="flex flex-col gap-1.5">
            <DialogPrimitive.Title className="text-[15px] font-semibold text-light-on-surface dark:text-dark-on-surface">
              {title}
            </DialogPrimitive.Title>
            {description ? (
              <DialogPrimitive.Description className="text-[13px] text-light-muted-text dark:text-dark-muted-text leading-relaxed">
                {description}
              </DialogPrimitive.Description>
            ) : (
              <DialogPrimitive.Description className="sr-only">{title}</DialogPrimitive.Description>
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
        </DialogPrimitive.Content>
        </div>
      </DialogPrimitive.Portal>
    </DialogPrimitive.Root>
  );
}
