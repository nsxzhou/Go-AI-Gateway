import type { ReactNode } from "react";
import type { CircuitState, ProtocolMode, TenantStatus, VirtualKeyStatus } from "../../api/types";
import {
  CIRCUIT_STATE_LABELS,
  PROTOCOL_MODE_LABELS,
  TENANT_STATUS_LABELS,
  VIRTUAL_KEY_STATUS_LABELS,
} from "../../lib/domainCopy";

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
          {CIRCUIT_STATE_LABELS.closed}
        </Badge>
      );
    case "half_open":
      return (
        <Badge tone="warning" dot>
          {CIRCUIT_STATE_LABELS.half_open}
        </Badge>
      );
    case "open":
      return (
        <Badge tone="danger" dot>
          {CIRCUIT_STATE_LABELS.open}
        </Badge>
      );
  }
}

export function TenantStatusBadge({ status }: { status: TenantStatus }) {
  return status === "active" ? (
    <Badge tone="success" dot>
      {TENANT_STATUS_LABELS.active}
    </Badge>
  ) : (
    <Badge tone="neutral" dot>
      {TENANT_STATUS_LABELS.disabled}
    </Badge>
  );
}

export function VirtualKeyStatusBadge({ status }: { status: VirtualKeyStatus }) {
  if (status === "active") {
    return (
      <Badge tone="success" dot>
        {VIRTUAL_KEY_STATUS_LABELS.active}
      </Badge>
    );
  }
  if (status === "disabled") {
    return (
      <Badge tone="warning" dot>
        {VIRTUAL_KEY_STATUS_LABELS.disabled}
      </Badge>
    );
  }
  return (
    <Badge tone="danger" dot>
      {VIRTUAL_KEY_STATUS_LABELS.revoked}
    </Badge>
  );
}

export function ProtocolModeBadge({ mode }: { mode: ProtocolMode }) {
  if (mode === "dual") {
    return <Badge tone="info">{PROTOCOL_MODE_LABELS.dual}</Badge>;
  }
  if (mode === "responses_only") {
    return <Badge tone="neutral">{PROTOCOL_MODE_LABELS.responses_only}</Badge>;
  }
  return <Badge tone="neutral">{PROTOCOL_MODE_LABELS.chat_completions_only}</Badge>;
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
