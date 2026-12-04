import type { ReactNode } from "react";
import type { CircuitState, ProtocolMode, TenantStatus, VirtualKeyStatus } from "../../api/types";

type Tone = "neutral" | "success" | "warning" | "danger" | "info";

const toneClasses: Record<Tone, string> = {
  neutral: "bg-[var(--bg-muted)] text-[var(--text-secondary)]",
  success: "bg-[var(--status-ok-bg)] text-[var(--status-ok)]",
  warning: "bg-[var(--status-warn-bg)] text-[var(--status-warn)]",
  danger: "bg-[var(--status-err-bg)] text-[var(--status-err)]",
  info: "bg-[var(--accent-brand-soft)] text-[var(--accent-brand-text)]",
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
      className={`inline-flex items-center gap-1.5 px-2 py-0.5 text-xs font-semibold rounded-[5px] whitespace-nowrap ${toneClasses[tone]} ${className}`}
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
          Closed
        </Badge>
      );
    case "half_open":
      return (
        <Badge tone="warning" dot>
          Half-Open
        </Badge>
      );
    case "open":
      return (
        <Badge tone="danger" dot>
          Open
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
      禁用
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
        禁用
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
    return <Badge tone="info">Dual</Badge>;
  }
  if (mode === "responses_only") {
    return <Badge tone="neutral">Responses</Badge>;
  }
  return <Badge tone="neutral">Chat Only</Badge>;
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
