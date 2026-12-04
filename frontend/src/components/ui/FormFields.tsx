import type {
  InputHTMLAttributes,
  ReactNode,
  SelectHTMLAttributes,
  TextareaHTMLAttributes,
} from "react";
import { ChevronDown, Search, X } from "lucide-react";

export function Field({
  label,
  htmlFor,
  hint,
  error,
  required,
  children,
}: {
  label: string;
  htmlFor?: string;
  hint?: string;
  error?: string;
  required?: boolean;
  children: ReactNode;
}) {
  return (
    <div className="space-y-1.5">
      <div className="flex items-center justify-between gap-2">
        <label htmlFor={htmlFor} className="block text-xs font-medium text-[var(--text-secondary)]">
          {label}
          {required ? <span className="text-[var(--status-err)] ml-0.5">*</span> : null}
        </label>
        {hint ? <span className="text-xs text-[var(--text-muted)]">{hint}</span> : null}
      </div>
      {children}
      {error ? <p className="text-xs text-[var(--status-err)] m-0">{error}</p> : null}
    </div>
  );
}

const baseControlClass =
  "rounded-[7px] border border-[var(--border-subtle)] bg-[var(--bg-surface)] px-3 py-1.5 text-base sm:text-sm text-[var(--text-primary)] placeholder:text-[var(--text-muted)] focus:border-[var(--accent-brand)] focus:outline-none focus:ring-2 focus:ring-[var(--accent-brand)]/20 disabled:bg-[var(--bg-muted)] disabled:text-[var(--text-muted)]";

function resolveWidth(className: string): string {
  return /\bw-/.test(className) ? "" : "w-full";
}

export function TextInput({
  className = "",
  ...rest
}: InputHTMLAttributes<HTMLInputElement>) {
  return <input className={`${resolveWidth(className)} ${baseControlClass} h-9 ${className}`} {...rest} />;
}

export function SelectInput({
  className = "",
  children,
  ...rest
}: SelectHTMLAttributes<HTMLSelectElement>) {
  const widthCls = resolveWidth(className);
  const wrapperClasses = className
    .split(/\s+/)
    .filter((c) => /^(!?w-|shrink|flex-|min-w-|max-w-)/.test(c))
    .join(" ");
  const selectClasses = className
    .split(/\s+/)
    .filter((c) => !/^(!?w-|shrink|flex-|min-w-|max-w-)/.test(c))
    .join(" ");

  return (
    <div className={`relative ${widthCls} ${wrapperClasses}`}>
      <select
        className={`w-full appearance-none ${baseControlClass} h-9 pr-8 cursor-pointer ${selectClasses}`}
        {...rest}
      >
        {children}
      </select>
      <ChevronDown className="h-3.5 w-3.5 text-[var(--text-muted)] pointer-events-none absolute right-2.5 top-1/2 -translate-y-1/2" />
    </div>
  );
}

export function TextareaInput({
  className = "",
  ...rest
}: TextareaHTMLAttributes<HTMLTextAreaElement>) {
  return <textarea className={`${resolveWidth(className)} ${baseControlClass} ${className}`} {...rest} />;
}

export function SearchInput({
  value,
  onChange,
  placeholder = "搜索...",
  ariaLabel = "搜索",
  className = "",
}: {
  value: string;
  onChange: (next: string) => void;
  placeholder?: string;
  ariaLabel?: string;
  className?: string;
}) {
  return (
    <div className={`relative ${className}`}>
      <Search className="h-3.5 w-3.5 text-[var(--text-muted)] absolute left-3 top-1/2 -translate-y-1/2 pointer-events-none" />
      <input
        type="text"
        aria-label={ariaLabel}
        value={value}
        onChange={(e) => onChange(e.target.value)}
        placeholder={placeholder}
        className={`w-full ${baseControlClass} h-8 pl-8 pr-8 sm:text-xs`}
      />
      {value ? (
        <button
          type="button"
          onClick={() => onChange("")}
          aria-label="清空搜索"
          className="absolute right-2 top-1/2 -translate-y-1/2 p-0.5 rounded text-[var(--text-muted)] hover:text-[var(--text-primary)] cursor-pointer"
        >
          <X className="h-3.5 w-3.5" />
        </button>
      ) : null}
    </div>
  );
}

export function SegmentedControl<T extends string>({
  options,
  value,
  onChange,
  ariaLabel,
  className = "",
}: {
  options: Array<{ value: T; label: string; count?: number }>;
  value: T;
  onChange: (next: T) => void;
  ariaLabel?: string;
  className?: string;
}) {
  return (
    <div
      role="tablist"
      aria-label={ariaLabel}
      className={`inline-flex items-center rounded-[7px] bg-[var(--bg-muted)] p-0.5 ${className}`}
    >
      {options.map((opt) => {
        const active = opt.value === value;
        return (
          <button
            key={opt.value}
            type="button"
            role="tab"
            aria-selected={active}
            onClick={() => onChange(opt.value)}
            className={`inline-flex items-center gap-1.5 px-2.5 py-1 text-xs font-medium rounded-[5px] transition-colors cursor-pointer whitespace-nowrap ${
              active
                ? "bg-[var(--bg-surface)] text-[var(--text-primary)] font-semibold shadow-xs"
                : "text-[var(--text-secondary)] hover:text-[var(--text-primary)]"
            }`}
          >
            <span>{opt.label}</span>
            {opt.count !== undefined ? (
              <span className="font-mono text-xs text-[var(--text-muted)] tabular-nums">
                {opt.count}
              </span>
            ) : null}
          </button>
        );
      })}
    </div>
  );
}

export function SwitchToggle({
  checked,
  onCheckedChange,
  label,
  description,
  ariaLabel,
  disabled = false,
  size = "md",
  id,
}: {
  checked: boolean;
  onCheckedChange: (next: boolean) => void;
  label?: string;
  description?: string;
  ariaLabel?: string;
  disabled?: boolean;
  size?: "sm" | "md";
  id?: string;
}) {
  const buttonEl = (
    <button
      id={id}
      type="button"
      role="switch"
      aria-checked={checked}
      aria-label={ariaLabel ?? label}
      disabled={disabled}
      onClick={() => onCheckedChange(!checked)}
      className={`relative inline-flex shrink-0 items-center rounded-full transition-colors cursor-pointer disabled:opacity-45 disabled:cursor-not-allowed ${
        size === "sm" ? "h-[18px] w-8" : "h-5 w-9"
      } ${checked ? "bg-[var(--accent-brand)]" : "bg-[var(--border-strong)]"}`}
    >
      <span
        className={`inline-block transform rounded-full bg-white shadow-xs transition-transform ${
          size === "sm" ? "h-3.5 w-3.5" : "h-3.5 w-3.5"
        } ${
          checked
            ? size === "sm"
              ? "translate-x-[15px]"
              : "translate-x-[18px]"
            : "translate-x-[2px]"
        }`}
      />
    </button>
  );

  if (!label && !description) {
    return buttonEl;
  }

  return (
    <div className="flex items-center justify-between gap-3">
      <div className="min-w-0">
        {label ? (
          <label htmlFor={id} className="text-xs font-medium text-[var(--text-primary)] cursor-pointer">
            {label}
          </label>
        ) : null}
        {description ? (
          <p className="text-xs text-[var(--text-muted)] m-0 mt-0.5">{description}</p>
        ) : null}
      </div>
      {buttonEl}
    </div>
  );
}
