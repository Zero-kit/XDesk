import React from "react";

export function Card({
  children,
  className = "",
}: {
  children: React.ReactNode;
  className?: string;
}) {
  return (
    <section
      className={`bg-light-surface dark:bg-dark-surface border border-light-border dark:border-dark-border rounded-lg p-6 ${className}`}
    >
      {children}
    </section>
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
      className={`relative inline-flex h-6 w-11 shrink-0 cursor-pointer rounded-full border-2 border-transparent transition-colors duration-150 ${
        checked
          ? "bg-light-primary dark:bg-dark-primary"
          : "bg-light-border-strong dark:bg-dark-border-strong"
      }`}
    >
      <span
        className={`pointer-events-none inline-block h-5 w-5 rounded-full shadow-sm transition-transform duration-150 ${
          checked
            ? "translate-x-5 bg-light-on-primary dark:bg-dark-on-primary"
            : "translate-x-0 bg-light-surface dark:bg-dark-muted-text"
        }`}
      />
    </button>
  );
}

export interface SegmentOption<T extends string | number> {
  value: T;
  label: string;
  mono?: boolean;
  disabled?: boolean;
}

export function SegmentedControl<T extends string | number>({
  value,
  options,
  onChange,
  ariaLabel,
}: {
  value: T | null;
  options: SegmentOption<T>[];
  onChange: (next: T) => void;
  ariaLabel: string;
}) {
  return (
    <div
      role="tablist"
      aria-label={ariaLabel}
      className="inline-flex flex-wrap items-center p-1 rounded bg-light-surface-subtle dark:bg-dark-surface-subtle border border-light-border dark:border-dark-border gap-1"
    >
      {options.map((opt) => {
        const active = opt.value === value;
        return (
          <button
            key={String(opt.value)}
            role="tab"
            aria-selected={active}
            disabled={opt.disabled}
            type="button"
            onClick={() => !opt.disabled && onChange(opt.value)}
            className={`px-3 py-1 rounded-sm text-[13px] font-medium transition-colors duration-150 ${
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
      <div className="flex flex-col gap-1 min-w-0 flex-1">
        <span className="text-[14px] font-medium text-light-on-surface dark:text-dark-on-surface">
          {title}
        </span>
        {description && (
          <span className="text-[13px] text-light-muted-text dark:text-dark-muted-text leading-relaxed">
            {description}
          </span>
        )}
      </div>
      <div className="shrink-0">{control}</div>
    </div>
  );
}
