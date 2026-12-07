import { useState, type ReactNode } from "react";
import { AlertCircle, Check, CheckCircle2, Copy, RefreshCw } from "lucide-react";
import { Button } from "./Button";

export function SkeletonRows({ rows = 4 }: { rows?: number }) {
  return (
    <div className="space-y-2.5 py-2" aria-label="加载中">
      {Array.from({ length: rows }).map((_, i) => (
        <div
          key={i}
          className="h-10 rounded-[var(--radius-sm)] gw-skeleton"
          style={{ width: i === rows - 1 && rows > 2 ? "78%" : "100%" }}
        />
      ))}
    </div>
  );
}

export function EmptyState({
  icon,
  title,
  description,
  action,
}: {
  icon?: ReactNode;
  title: string;
  description?: string;
  action?: ReactNode;
}) {
  return (
    <div className="flex flex-col items-center justify-center text-center py-12 px-6">
      {icon ? (
        <div className="mb-3.5 h-12 w-12 rounded-[var(--radius-md)] gw-well ring-1 ring-inset ring-[var(--border-hairline)] flex items-center justify-center text-[var(--text-muted)]">
          {icon}
        </div>
      ) : null}
      <h3 className="text-sm font-semibold text-[var(--text-primary)] m-0">{title}</h3>
      {description ? (
        <p className="mt-1.5 text-xs text-[var(--text-muted)] max-w-md leading-relaxed mb-0">
          {description}
        </p>
      ) : null}
      {action ? <div className="mt-4">{action}</div> : null}
    </div>
  );
}

export function ErrorBanner({
  title = "请求失败",
  message,
  onRetry,
}: {
  title?: string;
  message: string;
  onRetry?: () => void;
}) {
  return (
    <div
      role="alert"
      className="gw-notice-in flex items-start justify-between gap-3 px-4 py-3 rounded-[var(--radius-md)] border border-[var(--status-err-border)] bg-[var(--status-err-bg)] text-[var(--status-err)] shadow-[var(--shadow-control)]"
    >
      <div className="flex items-start gap-2.5 min-w-0">
        <AlertCircle className="h-4 w-4 shrink-0 mt-0.5" />
        <div className="min-w-0">
          <div className="text-sm font-semibold">{title}</div>
          <div className="text-xs opacity-90 mt-0.5 break-words">{message}</div>
        </div>
      </div>
      {onRetry ? (
        <Button
          variant="secondary"
          size="sm"
          icon={<RefreshCw className="h-3.5 w-3.5" />}
          onClick={onRetry}
        >
          重试
        </Button>
      ) : null}
    </div>
  );
}

export function ActionNotice({
  tone,
  text,
  action,
}: {
  tone: "ok" | "err";
  text: string;
  action?: ReactNode;
}) {
  return (
    <div
      role={tone === "err" ? "alert" : "status"}
      className={`gw-notice-in flex flex-wrap items-center justify-between gap-2 px-4 py-2.5 rounded-[var(--radius-md)] border text-xs font-medium shadow-[var(--shadow-control)] ${
        tone === "ok"
          ? "bg-[var(--status-ok-bg)] border-[var(--status-ok-border)] text-[var(--status-ok)]"
          : "bg-[var(--status-err-bg)] border-[var(--status-err-border)] text-[var(--status-err)]"
      }`}
    >
      <div className="flex items-center gap-2 min-w-0">
        {tone === "ok" ? (
          <CheckCircle2 className="h-3.5 w-3.5 shrink-0" />
        ) : (
          <AlertCircle className="h-3.5 w-3.5 shrink-0" />
        )}
        <span>{text}</span>
      </div>
      {action ? <div className="shrink-0">{action}</div> : null}
    </div>
  );
}

export function CopyButton({
  value,
  label = "复制",
  copiedLabel = "已复制",
  size = "sm",
  onCopied,
}: {
  value: string;
  label?: string;
  copiedLabel?: string;
  size?: "sm" | "md";
  onCopied?: () => void;
}) {
  const [copied, setCopied] = useState(false);

  const handleCopy = async () => {
    try {
      await navigator.clipboard.writeText(value);
      setCopied(true);
      onCopied?.();
      window.setTimeout(() => setCopied(false), 1800);
    } catch {
      // Fallback copy unavailable in non-secure context; ignore silently.
    }
  };

  return (
    <Button
      variant="secondary"
      size={size}
      icon={
        copied ? (
          <Check className="h-3.5 w-3.5 text-[var(--status-ok)]" />
        ) : (
          <Copy className="h-3.5 w-3.5" />
        )
      }
      onClick={() => void handleCopy()}
    >
      {copied ? copiedLabel : label}
    </Button>
  );
}
