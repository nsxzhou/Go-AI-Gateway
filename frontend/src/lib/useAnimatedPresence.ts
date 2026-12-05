import { useEffect, useState } from "react";

function shouldSkipExitAnimation(): boolean {
  if (typeof window === "undefined") {
    return true;
  }
  if (typeof navigator !== "undefined" && /jsdom/i.test(navigator.userAgent)) {
    return true;
  }
  return window.matchMedia?.("(prefers-reduced-motion: reduce)").matches ?? false;
}

export function useAnimatedPresence(
  open: boolean,
  exitMs = 160,
): {
  isMounted: boolean;
  dataState: "open" | "closed";
} {
  const [exiting, setExiting] = useState(false);
  const [prevOpen, setPrevOpen] = useState(open);

  if (open !== prevOpen) {
    setPrevOpen(open);
    if (open) {
      setExiting(false);
    } else if (!shouldSkipExitAnimation()) {
      setExiting(true);
    } else {
      setExiting(false);
    }
  }

  useEffect(() => {
    if (!exiting) return;
    const timer = window.setTimeout(() => {
      setExiting(false);
    }, exitMs);
    return () => window.clearTimeout(timer);
  }, [exiting, exitMs]);

  return {
    isMounted: open || exiting,
    dataState: open ? "open" : "closed",
  };
}
