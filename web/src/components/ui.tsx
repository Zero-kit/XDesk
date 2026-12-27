import { tr } from "../i18n/index.ts";
import React from "react";
import { useIsomorphicLayoutEffect } from "../hooks/useIsomorphicLayoutEffect";
import { clsx, type ClassValue } from "clsx";
import { twMerge } from "tailwind-merge";
import { cva } from "class-variance-authority";
import * as Dropdown from "@radix-ui/react-dropdown-menu";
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
  value: number | null;
  label: string;
  className?: string;
}) {
  const percent = value !== null && Number.isFinite(value) ? Math.max(0, Math.min(100, value)) : undefined;
  return (
    <div role="progressbar" aria-label={label} aria-valuenow={percent}
      className={cn("h-1.5 w-full overflow-hidden rounded-full bg-muted", className)}>
      {percent === undefined ? (
        <div className="progress-indeterminate h-full w-1/3 rounded-full bg-primary" />
      ) : (
        <div className="h-full origin-left rounded-full bg-primary motion-safe:transition-transform"
          style={{ transform: "scaleX(" + percent / 100 + ")" }} />
      )}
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
        "rounded-xl border border-border bg-card p-4 text-card-foreground shadow-sm sm:p-5",
        className,
      )}
    >
      {children}
    </section>
  );
}

const fieldClass = "h-9 min-w-0 rounded-md border border-input bg-card px-3 py-1.5 text-[13px] text-foreground placeholder:text-muted-foreground transition-colors hover:border-light-border-strong dark:hover:border-dark-border-strong focus-visible:border-ring focus-visible:outline-none disabled:cursor-not-allowed disabled:opacity-50";

export const StreamOverlayContext = React.createContext(false);

// All menus and dialogs share the same fullscreen portal destination.
const fullscreenListeners = new Set<() => void>();
function notifyFullscreen() {
  for (const update of fullscreenListeners) update();
}
function subscribeFullscreen(update: () => void) {
  if (!fullscreenListeners.size) document.addEventListener("fullscreenchange", notifyFullscreen);
  fullscreenListeners.add(update);
  return () => {
    fullscreenListeners.delete(update);
    if (!fullscreenListeners.size) document.removeEventListener("fullscreenchange", notifyFullscreen);
  };
}
function useFullscreenContainer() {
  return React.useSyncExternalStore(subscribeFullscreen,
    () => document.fullscreenElement instanceof HTMLElement ? document.fullscreenElement : undefined,
    () => undefined);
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
        <SelectPrimitive.Value placeholder={placeholder}>
          {options.find(option => option.value === value)?.label}
        </SelectPrimitive.Value>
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
          collisionPadding={8}
          className="z-[120] max-h-[min(15rem,var(--radix-select-content-available-height))] max-w-[calc(100vw-16px)] min-w-[var(--radix-select-trigger-width)] overflow-hidden rounded-md border border-border bg-card text-card-foreground shadow-md animate-modal-enter"
        >
          <SelectPrimitive.Viewport className="p-1">
            {options.map((opt) => (
              <SelectPrimitive.Item
                key={opt.value === "" ? EMPTY_SELECT_VALUE : opt.value}
                value={opt.value === "" ? EMPTY_SELECT_VALUE : opt.value}
                className="relative flex w-full cursor-pointer select-none items-center justify-between gap-2 rounded-sm px-2 py-1.5 text-[12px] outline-none data-[highlighted]:bg-muted data-[disabled]:pointer-events-none data-[disabled]:opacity-50"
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

export function Textarea({ className, ...props }: React.ComponentPropsWithoutRef<"textarea">) {
  return <textarea className={cn(fieldClass, "block h-auto w-full resize-y", className)} {...props} />;
}

export function DropdownMenu(props: React.ComponentProps<typeof Dropdown.Root>) {
  return <Dropdown.Root modal={false} {...props} />;
}

export const DropdownMenuTrigger = Dropdown.Trigger;
export const DropdownMenuAction = Dropdown.Item;

// HUD menus can also be opened from a display tab's context menu.
const ExistingTrigger = React.forwardRef<HTMLButtonElement, { target: HTMLButtonElement }>(
  function ExistingTrigger({ target }, ref) {
    React.useImperativeHandle(ref, () => target, [target]);
    return null;
  },
);

export function DropdownMenuContent({ children, className, anchor, onClose, ...props }:
  React.ComponentPropsWithoutRef<typeof Dropdown.Content> & {
    anchor?: React.RefObject<HTMLButtonElement>;
    onClose?: () => void;
  }) {
  if (typeof window === "undefined") return null;
  const target = anchor?.current;
  const content = (
    <Dropdown.Portal container={document.fullscreenElement ?? document.body}>
      <Dropdown.Content
        loop align="end" sideOffset={6} collisionPadding={8}
        onFocus={event => {
          const menu = event.currentTarget;
          if (event.target !== menu) return;
          // Pointer-opened menus also start on the selected (or first) action.
          queueMicrotask(() => {
            const selected = menu.querySelector<HTMLElement>('[aria-checked="true"]');
            if (document.activeElement === menu || (selected && menu.contains(document.activeElement))) {
              (selected ?? menu.querySelector<HTMLElement>('[role^="menuitem"]:not([disabled])'))?.focus({ preventScroll: true });
            }
          });
        }}
        data-stream-local-input={target ? "" : undefined}
        onCloseAutoFocus={event => {
          // A just-opened dialog or menu may already own focus.
          if (document.activeElement && document.activeElement !== document.body) event.preventDefault();
        }}
        onInteractOutside={event => {
          if (target?.contains(event.target as Node)) event.preventDefault();
        }}
        onClick={e => e.stopPropagation()}
        onMouseDown={e => e.stopPropagation()}
        onMouseUp={e => e.stopPropagation()}
        onMouseMove={e => e.stopPropagation()}
        onWheel={e => e.stopPropagation()}
        onKeyDownCapture={e => {
          if (e.key !== "Tab") return;
          // Resume native forward/backward tab order at the trigger, outside the portal.
          e.stopPropagation();
          const trigger = target ?? document.getElementById(e.currentTarget.getAttribute("aria-labelledby") ?? "");
          trigger?.focus({ preventScroll: true });
        }}
        onKeyDown={e => e.stopPropagation()}
        className={cn(
          "z-50 min-w-[160px] max-h-[var(--radix-dropdown-menu-content-available-height)] overflow-y-auto overscroll-contain rounded-md border p-1 shadow-md backdrop-blur-md outline-none pointer-events-auto cursor-default animate-modal-enter",
          target ? "stream-controls dark border-hud-border bg-hud-surface/90 text-hud-text" : "border-border bg-card/95 text-card-foreground",
          className,
        )}
        {...props}
      >
        {children}
      </Dropdown.Content>
    </Dropdown.Portal>
  );
  if (!anchor) return content;
  if (!target) return null;
  return (
    <DropdownMenu open onOpenChange={open => { if (!open) onClose?.(); }}>
      <Dropdown.Trigger asChild><ExistingTrigger target={target} /></Dropdown.Trigger>
      {content}
    </DropdownMenu>
  );
}

export function DropdownMenuItem({ children, onClick, danger, checked, className }: {
  children: React.ReactNode;
  onClick: () => void;
  danger?: boolean;
  checked?: boolean;
  className?: string;
}) {
  return (
    <Dropdown.Item asChild onSelect={onClick}>
      <button
        type="button"
        role={checked === undefined ? "menuitem" : "menuitemradio"}
        aria-checked={checked}
        className={cn(
          "w-full px-2 py-1.5 rounded-sm flex items-center justify-between gap-3 text-left text-[12px] outline-none transition-colors",
          danger
            ? "text-error-text dark:text-hud-danger data-[highlighted]:bg-error-surface dark:data-[highlighted]:bg-hud-danger-bg font-medium"
            : "text-card-foreground data-[highlighted]:bg-muted aria-checked:font-medium",
          className,
        )}
      >
        {children}
        {checked && <Check aria-hidden className="h-3.5 w-3.5 shrink-0 opacity-75" />}
      </button>
    </Dropdown.Item>
  );
}

export function DropdownMenuSeparator() {
  return <Dropdown.Separator className="-mx-1 my-1 h-px bg-border" />;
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
      className="relative inline-flex h-5 w-9 shrink-0 cursor-pointer items-center rounded-full border-2 border-transparent transition-colors duration-150 bg-light-border-strong dark:bg-dark-border-strong data-[state=checked]:bg-primary disabled:cursor-not-allowed disabled:opacity-50"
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


export function SegmentedControl<T extends string | number>({
  value,
  options,
  onChange,
  ariaLabel,
  displayTabs = false,
  iconOnly = false,
}: {
  value: T | null;
  options: SegmentOption<T>[];
  onChange: (next: T) => void;
  ariaLabel: string;
  displayTabs?: boolean;
  /** Use the option tooltip as the accessible name for each icon. */
  iconOnly?: boolean;
}) {
  const track = React.useRef<HTMLDivElement>(null);
  const tabStop = options.find(opt => !opt.disabled && opt.value === value)?.value
    ?? options.find(opt => !opt.disabled)?.value;
  useIsomorphicLayoutEffect(() => {
    if (!displayTabs) return;
    track.current?.querySelector('[aria-selected="true"]')?.scrollIntoView({ block: "nearest", inline: "nearest" });
  }, [displayTabs, value]);
  return (
    <div
      ref={track}
      role={displayTabs ? "tablist" : "radiogroup"}
      aria-label={ariaLabel}
      onKeyDown={event => {
        const key = event.key;
        const previous = key === "ArrowLeft" || (!displayTabs && key === "ArrowUp");
        const next = key === "ArrowRight" || (!displayTabs && key === "ArrowDown");
        if (!previous && !next && key !== "Home" && key !== "End") return;
        const items = Array.from(event.currentTarget.querySelectorAll<HTMLButtonElement>("button[role]:enabled"));
        const i = items.indexOf(event.target as HTMLButtonElement);
        if (i < 0) return;
        event.stopPropagation();
        event.preventDefault();
        const index = key === "Home" ? 0 : key === "End" ? items.length - 1
          : (i + (previous ? -1 : 1) + items.length) % items.length;
        if (i === index) return;
        items[index].focus();
        items[index].click();
      }}
      onKeyUp={event => {
        if (["ArrowLeft", "ArrowRight", "Home", "End"].includes(event.key) ||
          (!displayTabs && ["ArrowUp", "ArrowDown"].includes(event.key))) event.stopPropagation();
      }}
      className={cn("choice-list inline-flex p-0.5", iconOnly ? "flex-nowrap" : "gap-0.5",
        displayTabs && "min-w-0 flex-nowrap overflow-x-auto [scrollbar-width:none] [&::-webkit-scrollbar]:hidden")}
    >
      {options.map((opt) => {
        const active = opt.value === value;
        const button = (
          <button
            key={String(opt.value)}
            role={displayTabs ? "tab" : "radio"}
            aria-label={iconOnly ? opt.tip : undefined}
            aria-selected={displayTabs ? active : undefined}
            aria-checked={displayTabs ? undefined : active}
            data-state={active ? "active" : "inactive"}
            data-tip={opt.tip}
            onContextMenu={opt.onContextMenu}
            tabIndex={opt.value === tabStop ? 0 : -1}
            disabled={opt.disabled}
            type="button"
            onClick={() => !opt.disabled && onChange(opt.value)}
            className={cn("choice-item shrink-0", iconOnly
              ? "inline-flex size-7 items-center justify-center transition-colors [@media(any-pointer:coarse)]:size-9"
              : "px-2.5 py-1 text-xs", opt.mono && "font-mono tabular-nums")}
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
  description?: React.ReactNode;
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
        <span className="text-[14px] font-medium text-foreground">
          {title}
        </span>
        {description && (
          <span className="text-[13px] text-muted-foreground leading-relaxed [text-spacing-trim:space-all]">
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
  "ui-button inline-flex shrink-0 whitespace-nowrap items-center justify-center font-medium disabled:opacity-50 disabled:cursor-not-allowed",
  {
    variants: {
      variant: {
        primary:
          "border border-transparent bg-primary text-primary-foreground shadow-sm hover:opacity-90",
        secondary:
          "border border-border bg-card text-card-foreground hover:bg-muted",
        ghost:
          "border border-transparent bg-transparent text-muted-foreground hover:bg-muted hover:text-foreground",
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
        <DialogPrimitive.Overlay
          data-stream-local-input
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
          data-stream-local-input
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
          className={cn(
            "fixed left-1/2 top-1/2 z-50 w-[calc(100%-2rem)] max-w-sm [translate:-50%_-50%] pointer-events-auto bg-card border border-border rounded-xl max-h-[calc(100dvh-2rem)] overflow-y-auto text-card-foreground shadow-xl p-6 flex flex-col gap-4 cursor-default animate-modal-enter focus:outline-none",
            streamOverlay && "dark",
          )}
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
      </DialogPrimitive.Portal>
    </DialogPrimitive.Root>
  );
}

const feedbackTones = {
  info: "text-muted-foreground",
  success: "text-emerald-text dark:text-online",
  error: "text-error-text dark:text-hud-danger",
};

export const InlineFeedback = React.forwardRef<HTMLSpanElement, React.ComponentPropsWithoutRef<"span"> & {
  tone: keyof typeof feedbackTones;
}>(function InlineFeedback({ tone, className, children, ...props }, ref) {
  return (
    <span {...props} ref={ref} role={tone === "error" ? "alert" : "status"}
      className={cn("block min-w-0 [overflow-wrap:anywhere]", feedbackTones[tone], className)}>
      {children}
    </span>
  );
});
