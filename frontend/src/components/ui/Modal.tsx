import * as Dialog from "@radix-ui/react-dialog";
import { X } from "lucide-react";
import type { ReactNode } from "react";
import { useAnimatedPresence } from "../../lib/useAnimatedPresence";
import { Button } from "./Button";

interface ModalProps {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  title: string;
  description?: string;
  children: ReactNode;
  footer?: ReactNode;
  preventOutsideClose?: boolean;
  maxWidthClass?: string;
}

export function Modal({
  open,
  onOpenChange,
  title,
  description,
  children,
  footer,
  preventOutsideClose = false,
  maxWidthClass = "max-w-md",
}: ModalProps) {
  const { isMounted, dataState } = useAnimatedPresence(open, 150);

  return (
    <Dialog.Root open={open} onOpenChange={onOpenChange}>
      {isMounted ? (
        <Dialog.Portal forceMount>
          <Dialog.Overlay
            forceMount
            data-state={dataState}
            className={`gw-overlay fixed inset-0 z-50 bg-black/45 backdrop-blur-[2px] ${
              dataState === "closed" ? "pointer-events-none" : ""
            }`}
          />
          <Dialog.Content
            forceMount
            data-state={dataState}
            onPointerDownOutside={(e) => {
              if (preventOutsideClose) {
                e.preventDefault();
              }
            }}
            onEscapeKeyDown={(e) => {
              if (preventOutsideClose) {
                e.preventDefault();
              }
            }}
            className={`gw-modal gw-panel-elevated fixed left-1/2 top-1/2 z-50 w-[calc(100%-2rem)] ${maxWidthClass} max-h-[90dvh] rounded-[var(--radius-lg)] text-[var(--text-primary)] flex flex-col focus:outline-none ${
              dataState === "closed" ? "pointer-events-none" : ""
            }`}
          >
            <div className="flex items-start justify-between gap-4 px-5 py-4 border-b border-[var(--border-hairline)] shrink-0">
              <div>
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
              {!preventOutsideClose ? (
                <Dialog.Close
                  aria-label="关闭弹窗"
                  className="p-1.5 rounded-[var(--radius-xs)] text-[var(--text-muted)] hover:text-[var(--text-primary)] hover:bg-[var(--bg-muted)] transition-colors cursor-pointer focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-[var(--accent-brand-ring)]"
                >
                  <X className="h-4 w-4" />
                </Dialog.Close>
              ) : null}
            </div>
            <div className="px-5 py-4 overflow-y-auto flex-1">{children}</div>
            {footer ? (
              <div className="px-5 py-3.5 border-t border-[var(--border-hairline)] bg-[var(--bg-surface-sub)] rounded-b-[var(--radius-lg)] flex items-center justify-end gap-2.5 shrink-0">
                {footer}
              </div>
            ) : null}
          </Dialog.Content>
        </Dialog.Portal>
      ) : null}
    </Dialog.Root>
  );
}

interface ConfirmDialogProps {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  title: string;
  description: string;
  confirmLabel: string;
  variant?: "danger" | "primary";
  loading?: boolean;
  error?: string | null;
  onConfirm: () => void | Promise<void>;
}

export function ConfirmDialog({
  open,
  onOpenChange,
  title,
  description,
  confirmLabel,
  variant = "danger",
  loading = false,
  error = null,
  onConfirm,
}: ConfirmDialogProps) {
  return (
    <Modal
      open={open}
      onOpenChange={onOpenChange}
      title={title}
      footer={
        <>
          <Button
            variant="secondary"
            size="sm"
            onClick={() => onOpenChange(false)}
            disabled={loading}
          >
            取消
          </Button>
          <Button variant={variant} size="sm" loading={loading} onClick={() => void onConfirm()}>
            {confirmLabel}
          </Button>
        </>
      }
    >
      <p className="text-sm text-[var(--text-secondary)] leading-relaxed m-0">{description}</p>
      {error ? (
        <div
          role="alert"
          className="gw-notice-in mt-3 rounded-[var(--radius-sm)] border border-[var(--status-err-border)] bg-[var(--status-err-bg)] px-3 py-2 text-xs text-[var(--status-err)] break-words"
        >
          {error}
        </div>
      ) : null}
    </Modal>
  );
}
