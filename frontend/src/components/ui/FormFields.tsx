import {
  useCallback,
  useLayoutEffect,
  useRef,
  type InputHTMLAttributes,
  type ReactNode,
  type SelectHTMLAttributes,
  type TextareaHTMLAttributes,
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
  "rounded-[var(--radius-sm)] border border-[var(--border-subtle)] bg-[var(--bg-surface)] px-3 py-1.5 text-base sm:text-sm text-[var(--text-primary)] placeholder:text-[var(--text-muted)] shadow-[var(--shadow-inset-well)] transition-[border-color,box-shadow,background-color] duration-150 ease-[var(--ease-snap)] hover:border-[var(--border-strong)] focus:border-[var(--accent-brand)] focus:outline-none focus:ring-3 focus:ring-[var(--accent-brand-ring)] disabled:bg-[var(--bg-muted)] disabled:text-[var(--text-muted)] disabled:hover:border-[var(--border-subtle)]";

const WRAPPER_CLASS_RE = /^(?:[a-z0-9-]+:)*(!?w-|shrink|flex-|min-w-|max-w-|basis-)/;
const WIDTH_CLASS_RE = /^(?:[a-z0-9-]+:)*!?w-/;

function resolveWidth(className: string): string {
  return className.split(/\s+/).some((c) => WIDTH_CLASS_RE.test(c)) ? "" : "w-full";
}

export function TextInput({
  className = "",
  ...rest
}: InputHTMLAttributes<HTMLInputElement>) {
  return (
    <input
      className={`${resolveWidth(className)} ${baseControlClass} h-[34px] ${className}`}
      {...rest}
    />
  );
}

export function SelectInput({
  className = "",
  children,
  ...rest
}: SelectHTMLAttributes<HTMLSelectElement>) {
  const widthCls = resolveWidth(className);
  const tokens = className.split(/\s+/).filter(Boolean);
  const wrapperClasses = tokens.filter((c) => WRAPPER_CLASS_RE.test(c)).join(" ");
  const selectClasses = tokens.filter((c) => !WRAPPER_CLASS_RE.test(c)).join(" ");

  return (
    <div className={`relative ${widthCls} ${wrapperClasses}`}>
      <select
        className={`w-full appearance-none ${baseControlClass} h-[34px] pr-8 cursor-pointer ${selectClasses}`}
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
  return (
    <textarea
      className={`${resolveWidth(className)} ${baseControlClass} ${className}`}
      {...rest}
    />
  );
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
        className={`w-full ${baseControlClass} h-[34px] pl-8 pr-8 sm:text-xs`}
      />
      {value ? (
        <button
          type="button"
          onClick={() => onChange("")}
          aria-label="清空搜索"
          className="absolute right-2 top-1/2 -translate-y-1/2 p-0.5 rounded text-[var(--text-muted)] hover:text-[var(--text-primary)] hover:bg-[var(--bg-muted)] transition-colors cursor-pointer"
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
  const trackRef = useRef<HTMLDivElement | null>(null);
  const indicatorRef = useRef<HTMLSpanElement | null>(null);
  const tabRefs = useRef<Map<string, HTMLButtonElement>>(new Map());
  const hasPositionedRef = useRef(false);

  const positionIndicator = useCallback(
    (animate: boolean) => {
      const indicator = indicatorRef.current;
      const activeBtn = tabRefs.current.get(value);
      if (!indicator || !activeBtn) return;

      const x = activeBtn.offsetLeft;
      const width = activeBtn.offsetWidth;
      if (width <= 0) {
        indicator.style.opacity = "0";
        return;
      }

      if (!animate) {
        indicator.style.transition = "none";
      } else {
        indicator.style.transition = "";
      }

      indicator.style.width = `${width}px`;
      indicator.style.transform = `translate3d(${x}px, 0, 0)`;
      indicator.style.opacity = "1";

      if (!animate) {
        void indicator.offsetWidth;
        indicator.style.transition = "";
      }
    },
    [value],
  );

  useLayoutEffect(() => {
    const animate = hasPositionedRef.current;
    positionIndicator(animate);
    hasPositionedRef.current = true;
  }, [positionIndicator, options]);

  useLayoutEffect(() => {
    const track = trackRef.current;
    if (!track || typeof ResizeObserver === "undefined") return;

    const ro = new ResizeObserver(() => {
      positionIndicator(false);
    });
    ro.observe(track);

    let cancelled = false;
    void document.fonts?.ready?.then(() => {
      if (!cancelled) positionIndicator(false);
    });

    return () => {
      cancelled = true;
      ro.disconnect();
    };
  }, [positionIndicator]);

  return (
    <div
      ref={trackRef}
      role="tablist"
      aria-label={ariaLabel}
      className={`relative inline-flex h-[34px] items-center rounded-[var(--radius-sm)] bg-[var(--bg-well)] shadow-[var(--shadow-inset-well)] p-[3px] ${className}`}
    >
      <span
        ref={indicatorRef}
        aria-hidden="true"
        style={{ opacity: 0 }}
        className="pointer-events-none absolute left-0 top-[3px] bottom-[3px] z-0 rounded-[var(--radius-xs)] bg-[var(--bg-surface)] shadow-[var(--shadow-control)] transition-[transform,width] duration-220 ease-[var(--ease-spring)]"
      />
      {options.map((opt) => {
        const active = opt.value === value;
        return (
          <button
            key={opt.value}
            ref={(el) => {
              if (el) tabRefs.current.set(opt.value, el);
              else tabRefs.current.delete(opt.value);
            }}
            type="button"
            role="tab"
            aria-selected={active}
            onClick={() => onChange(opt.value)}
            className={`relative z-10 inline-flex h-7 items-center gap-1.5 px-2.5 text-xs rounded-[var(--radius-xs)] transition-colors duration-150 cursor-pointer whitespace-nowrap focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-[var(--accent-brand-ring)] ${
              active
                ? "text-[var(--text-primary)] font-semibold"
                : "text-[var(--text-secondary)] font-medium hover:text-[var(--text-primary)]"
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
      className={`group relative inline-flex shrink-0 items-center rounded-full shadow-[var(--shadow-inset-well)] ring-1 ring-inset transition-[background-color,box-shadow] duration-180 ease-[var(--ease-snap)] cursor-pointer disabled:opacity-45 disabled:cursor-not-allowed focus-visible:outline-none focus-visible:ring-3 focus-visible:ring-[var(--accent-brand-ring)] ${
        size === "sm" ? "h-[19px] w-[34px]" : "h-[22px] w-10"
      } ${
        checked
          ? "bg-[var(--accent-brand)] ring-black/10"
          : "bg-[var(--border-strong)] ring-[var(--border-hairline)]"
      }`}
    >
      <span
        className={`inline-block rounded-full bg-white shadow-[0_1px_2px_rgba(0,0,0,0.22)] transition-[transform,width] duration-220 ease-[var(--ease-spring)] ${
          size === "sm"
            ? "h-[15px] w-[15px] group-enabled:group-active:w-[17px]"
            : "h-[18px] w-[18px] group-enabled:group-active:w-[20px]"
        } ${
          checked
            ? size === "sm"
              ? "translate-x-[17px] group-enabled:group-active:translate-x-[15px]"
              : "translate-x-[20px] group-enabled:group-active:translate-x-[18px]"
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
          <label
            htmlFor={id}
            className="text-xs font-medium text-[var(--text-primary)] cursor-pointer"
          >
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
