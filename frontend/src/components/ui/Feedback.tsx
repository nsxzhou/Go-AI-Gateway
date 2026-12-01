import { useState, type ReactNode } from "react";
import { AlertCircle, Check, Copy, RefreshCw } from "lucide-react";
import { Button } from "./Button";

export function SkeletonRows({ rows = 4 }: { rows?: number }) {
  return (
    <div className="space-y-3 py-2" aria-label="加载中">
      {Array.from({ length: rows }).map((_, i) => (
        <div key={i} className="h-10 w-full rounded-lg bg-slate-100 animate-pulse" />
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
  description: string;
  action?: ReactNode;
}) {
  return (
    <div className="flex flex-col items-center justify-center text-center py-12 px-6 rounded-xl border border-dashed border-slate-200 bg-slate-50/50">
      {icon ? <div className="mb-3 text-slate-400">{icon}</div> : null}
      <h3 className="text-sm font-semibold text-slate-900 m-0">{title}</h3>
      <p className="mt-1.5 text-xs text-slate-500 max-w-md leading-relaxed mb-0">{description}</p>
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
      className="flex items-start justify-between gap-3 px-4 py-3 rounded-xl border border-red-200 bg-red-50/80 text-red-900"
    >
      <div className="flex items-start gap-2.5 min-w-0">
        <AlertCircle className="h-4 w-4 text-red-600 shrink-0 mt-0.5" />
        <div className="min-w-0">
          <div className="text-sm font-medium">{title}</div>
          <div className="text-xs text-red-700 mt-0.5 break-words">{message}</div>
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
      icon={copied ? <Check className="h-3.5 w-3.5 text-emerald-600" /> : <Copy className="h-3.5 w-3.5" />}
      onClick={() => void handleCopy()}
    >
      {copied ? copiedLabel : label}
    </Button>
  );
}
