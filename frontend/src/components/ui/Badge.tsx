import type { ReactNode } from "react";
import type { CircuitState, ProtocolMode, TenantStatus, VirtualKeyStatus } from "../../api/types";

type Tone = "neutral" | "success" | "warning" | "danger" | "info";

const toneClasses: Record<Tone, string> = {
  neutral:
    "bg-[var(--bg-muted)] text-[var(--text-secondary)] ring-1 ring-inset ring-[var(--border-hairline)]",
  success:
    "bg-[var(--status-ok-bg)] text-[var(--status-ok)] ring-1 ring-inset ring-[var(--status-ok-border)]",
  warning:
    "bg-[var(--status-warn-bg)] text-[var(--status-warn)] ring-1 ring-inset ring-[var(--status-warn-border)]",
  danger:
    "bg-[var(--status-err-bg)] text-[var(--status-err)] ring-1 ring-inset ring-[var(--status-err-border)]",
  info:
    "bg-[var(--accent-brand-soft)] text-[var(--accent-brand-text)] ring-1 ring-inset ring-[var(--accent-brand-ring)]",
};

export function Badge({
  tone = "neutral",
  dot = false,
  children,
  className = "",
}: {
  tone?: Tone;
  dot?: boolean;
  children: ReactNode;
  className?: string;
}) {
  return (
    <span
      className={`inline-flex items-center gap-1.5 px-2 py-0.5 text-xs font-medium rounded-[var(--radius-xs)] whitespace-nowrap ${toneClasses[tone]} ${className}`}
    >
      {dot ? <span className="h-1.5 w-1.5 rounded-full bg-current shrink-0" /> : null}
      {children}
    </span>
  );
}

export function CircuitStateBadge({ state }: { state: CircuitState }) {
  switch (state) {
    case "closed":
      return (
        <Badge tone="success" dot>
          正常
        </Badge>
      );
    case "half_open":
      return (
        <Badge tone="warning" dot>
          半开探测
        </Badge>
      );
    case "open":
      return (
        <Badge tone="danger" dot>
          已熔断
        </Badge>
      );
  }
}

export function TenantStatusBadge({ status }: { status: TenantStatus }) {
  return status === "active" ? (
    <Badge tone="success" dot>
      启用
    </Badge>
  ) : (
    <Badge tone="neutral" dot>
      停用
    </Badge>
  );
}

export function VirtualKeyStatusBadge({ status }: { status: VirtualKeyStatus }) {
  if (status === "active") {
    return (
      <Badge tone="success" dot>
        启用
      </Badge>
    );
  }
  if (status === "disabled") {
    return (
      <Badge tone="warning" dot>
        停用
      </Badge>
    );
  }
  return (
    <Badge tone="danger" dot>
      已吊销
    </Badge>
  );
}

export function ProtocolModeBadge({ mode }: { mode: ProtocolMode }) {
  if (mode === "dual") {
    return <Badge tone="info">双协议</Badge>;
  }
  if (mode === "responses_only") {
    return <Badge tone="neutral">仅 Responses</Badge>;
  }
  return <Badge tone="neutral">仅 Chat</Badge>;
}

export function HttpStatusBadge({ status }: { status: number }) {
  if (status >= 200 && status < 300) {
    return (
      <Badge tone="success" className="tabular-nums font-mono">
        {status}
      </Badge>
    );
  }
  if (status >= 400 && status < 500) {
    return (
      <Badge tone="warning" className="tabular-nums font-mono">
        {status}
      </Badge>
    );
  }
  return (
    <Badge tone="danger" className="tabular-nums font-mono">
      {status}
    </Badge>
  );
}
