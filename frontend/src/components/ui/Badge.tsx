import type { ReactNode } from "react";
import type { CircuitState, ProtocolMode, TenantStatus, VirtualKeyStatus } from "../../api/types";

type Tone = "neutral" | "success" | "warning" | "danger" | "info";

const toneClasses: Record<Tone, string> = {
  neutral: "bg-slate-100 text-slate-700 border-slate-200",
  success: "bg-emerald-50 text-emerald-700 border-emerald-200",
  warning: "bg-amber-50 text-amber-800 border-amber-200",
  danger: "bg-red-50 text-red-700 border-red-200",
  info: "bg-blue-50 text-blue-700 border-blue-200",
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
  const dotColor: Record<Tone, string> = {
    neutral: "bg-slate-400",
    success: "bg-emerald-500",
    warning: "bg-amber-500",
    danger: "bg-red-500",
    info: "bg-blue-500",
  };
  return (
    <span
      className={`inline-flex items-center gap-1.5 px-2 py-0.5 text-xs font-medium rounded-md border whitespace-nowrap ${toneClasses[tone]} ${className}`}
    >
      {dot ? <span className={`h-1.5 w-1.5 rounded-full ${dotColor[tone]}`} /> : null}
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
      Active
    </Badge>
  ) : (
    <Badge tone="neutral" dot>
      Disabled
    </Badge>
  );
}

export function VirtualKeyStatusBadge({ status }: { status: VirtualKeyStatus }) {
  if (status === "active") {
    return (
      <Badge tone="success" dot>
        Active
      </Badge>
    );
  }
  if (status === "disabled") {
    return (
      <Badge tone="warning" dot>
        Disabled
      </Badge>
    );
  }
  return (
    <Badge tone="danger" dot>
      Revoked
    </Badge>
  );
}

export function ProtocolModeBadge({ mode }: { mode: ProtocolMode }) {
  if (mode === "dual") {
    return <Badge tone="info">Dual</Badge>;
  }
  if (mode === "responses_only") {
    return <Badge tone="neutral">Responses Only</Badge>;
  }
  return <Badge tone="neutral">Chat Completions Only</Badge>;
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
