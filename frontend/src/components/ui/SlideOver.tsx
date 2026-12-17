import * as Dialog from "@radix-ui/react-dialog";
import { X } from "lucide-react";
import type { ReactNode } from "react";
import { useAnimatedPresence } from "../../lib/useAnimatedPresence";

interface SlideOverProps {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  title: string;
  description?: string;
  children: ReactNode;
  footer?: ReactNode;
  widthClass?: string;
  customBodyLayout?: boolean;
}

export function SlideOver({
  open,
  onOpenChange,
  title,
  description,
  children,
  footer,
  widthClass = "max-w-lg",
  customBodyLayout = false,
}: SlideOverProps) {
  const { isMounted, dataState } = useAnimatedPresence(open, 170);

  return (
    <Dialog.Root open={open} onOpenChange={onOpenChange}>
      {isMounted ? (
        <Dialog.Portal forceMount>
          <Dialog.Overlay
            forceMount
            data-state={dataState}
            className={`gw-overlay fixed inset-0 z-40 bg-black/40 backdrop-blur-[2px] ${
              dataState === "closed" ? "pointer-events-none" : ""
            }`}
          />
          <Dialog.Content
            forceMount
            data-state={dataState}
            className={`gw-drawer-right gw-panel-elevated fixed inset-y-0 right-0 z-50 w-full ${widthClass} transition-[max-width] duration-200 ease-[var(--ease-out)] text-[var(--text-primary)] border-l border-[var(--border-subtle)] flex flex-col focus:outline-none ${
              dataState === "closed" ? "pointer-events-none" : ""
            }`}
          >
            <div className="flex items-start justify-between gap-4 px-6 py-4 border-b border-[var(--border-hairline)] shrink-0">
              <div className="min-w-0">
                <Dialog.Title className="text-base font-semibold text-[var(--text-primary)] tracking-tight">
                  {title}
                </Dialog.Title>
                {description ? (
                  <Dialog.Description className="mt-1 text-xs text-[var(--text-secondary)]">
                    {description}
                  </Dialog.Description>
                ) : (
                  <Dialog.Description className="sr-only">{title}</Dialog.Description>
                )}
              </div>
              <Dialog.Close
                aria-label="关闭面板"
                className="p-1.5 rounded-[var(--radius-xs)] text-[var(--text-muted)] hover:text-[var(--text-primary)] hover:bg-[var(--bg-muted)] transition-colors cursor-pointer focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-[var(--accent-brand-ring)]"
              >
                <X className="h-4 w-4" />
              </Dialog.Close>
            </div>
            {customBodyLayout ? (
              <div className="flex-1 min-h-0 flex flex-col">{children}</div>
            ) : (
              <div className="flex-1 overflow-y-auto px-6 py-5">{children}</div>
            )}
            {footer ? (
              <div className="px-6 py-4 border-t border-[var(--border-hairline)] bg-[var(--bg-surface-sub)] flex items-center justify-end gap-2.5 shrink-0">
                {footer}
              </div>
            ) : null}
          </Dialog.Content>
        </Dialog.Portal>
      ) : null}
    </Dialog.Root>
  );
}
