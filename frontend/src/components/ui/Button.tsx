import type { ButtonHTMLAttributes, ReactNode } from "react";
import { Loader2 } from "lucide-react";

type ButtonVariant = "primary" | "secondary" | "ghost" | "ghost-danger" | "danger" | "danger-soft";
type ButtonSize = "sm" | "md";

interface ButtonProps extends ButtonHTMLAttributes<HTMLButtonElement> {
  variant?: ButtonVariant;
  size?: ButtonSize;
  loading?: boolean;
  icon?: ReactNode;
}

const variantClasses: Record<ButtonVariant, string> = {
  primary:
    "bg-[var(--accent-brand)] text-[var(--accent-brand-ink)] hover:bg-[var(--accent-brand-hover)] shadow-[var(--shadow-primary-btn)] hover:shadow-[var(--shadow-primary-btn-hover)] disabled:opacity-50 disabled:shadow-none",
  secondary:
    "bg-[var(--bg-surface)] text-[var(--text-primary)] hover:bg-[var(--bg-surface-hover)] shadow-[var(--shadow-control)] hover:shadow-[var(--shadow-control-hover)] disabled:opacity-50 disabled:shadow-none",
  ghost:
    "bg-transparent text-[var(--text-secondary)] hover:bg-[var(--bg-muted)] hover:text-[var(--text-primary)] disabled:opacity-50",
  "ghost-danger":
    "bg-transparent text-[var(--status-err)] hover:bg-[var(--status-err-bg)] disabled:opacity-50 disabled:text-[var(--text-muted)]",
  danger:
    "bg-[#dc2626] text-white hover:bg-[#b91c1c] dark:bg-[#ef4444] dark:hover:bg-[#dc2626] shadow-[var(--shadow-danger-btn)] hover:shadow-[var(--shadow-danger-btn-hover)] disabled:opacity-50 disabled:shadow-none",
  "danger-soft":
    "bg-[var(--status-err-bg)] text-[var(--status-err)] ring-1 ring-inset ring-[var(--status-err-border)] hover:brightness-95 dark:hover:brightness-110 disabled:opacity-50",
};

const sizeClasses: Record<ButtonSize, string> = {
  sm: "h-8 px-2.5 text-xs gap-1.5",
  md: "h-[34px] px-3.5 text-[13px] gap-2",
};

export function Button({
  variant = "secondary",
  size = "md",
  loading = false,
  disabled,
  icon,
  children,
  className = "",
  type = "button",
  ...rest
}: ButtonProps) {
  const isDisabled = disabled || loading;
  return (
    <button
      type={type}
      disabled={isDisabled}
      className={`inline-flex items-center justify-center align-middle font-medium rounded-[var(--radius-sm)] transition-[background-color,box-shadow,transform,color,opacity,filter] duration-150 ease-[var(--ease-snap)] cursor-pointer enabled:active:scale-[0.98] enabled:active:translate-y-[0.5px] disabled:cursor-not-allowed whitespace-nowrap focus-visible:outline-none focus-visible:ring-3 focus-visible:ring-[var(--accent-brand-ring)] ${variantClasses[variant]} ${sizeClasses[size]} ${className}`}
      {...rest}
    >
      {loading ? <Loader2 className="h-3.5 w-3.5 animate-spin shrink-0" /> : icon ? icon : null}
      {children}
    </button>
  );
}
