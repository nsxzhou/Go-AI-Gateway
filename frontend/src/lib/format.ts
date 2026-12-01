export function formatNumber(value: number): string {
  return new Intl.NumberFormat("zh-CN").format(value);
}

export function formatCompactTokens(value: number): string {
  if (value >= 1_000_000) {
    return `${(value / 1_000_000).toFixed(2)}M`;
  }
  if (value >= 10_000) {
    return `${(value / 1_000).toFixed(1)}K`;
  }
  return formatNumber(value);
}

export function formatMs(value: number): string {
  if (!Number.isFinite(value) || value <= 0) {
    return "0 ms";
  }
  if (value >= 1000) {
    return `${(value / 1000).toFixed(2)} s`;
  }
  return `${Math.round(value)} ms`;
}

export function formatPercent(rate: number): string {
  if (!Number.isFinite(rate)) {
    return "0.0%";
  }
  return `${(rate * 100).toFixed(1)}%`;
}

export function formatDateTime(iso: string | null | undefined): string {
  if (!iso) {
    return "—";
  }
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) {
    return iso;
  }
  return d.toLocaleString("zh-CN", {
    year: "numeric",
    month: "2-digit",
    day: "2-digit",
    hour: "2-digit",
    minute: "2-digit",
    second: "2-digit",
    hour12: false,
  });
}

export function formatBucketLabel(iso: string, window: "1h" | "24h" | "7d"): string {
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) {
    return iso;
  }
  if (window === "7d") {
    return d.toLocaleString("zh-CN", {
      month: "2-digit",
      day: "2-digit",
      hour: "2-digit",
      minute: "2-digit",
      hour12: false,
    });
  }
  return d.toLocaleTimeString("zh-CN", {
    hour: "2-digit",
    minute: "2-digit",
    hour12: false,
  });
}

export function formatRelativeUntil(iso: string | null | undefined, nowMs = Date.now()): string {
  if (!iso) {
    return "—";
  }
  const target = new Date(iso).getTime();
  if (Number.isNaN(target)) {
    return "—";
  }
  const diffSec = Math.ceil((target - nowMs) / 1000);
  if (diffSec <= 0) {
    return "待半开探针";
  }
  return `剩余 ${diffSec}s`;
}
