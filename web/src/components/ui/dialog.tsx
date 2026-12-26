import { useEffect, useRef, type ReactNode } from "react";
import { Button } from "./button";

/** ConfirmDialog is a modal yes/no question (native <dialog>, focus-trapped). */
export function ConfirmDialog({
  open,
  text,
  confirm,
  cancel,
  danger,
  onConfirm,
  onClose,
}: {
  open: boolean;
  text: ReactNode;
  confirm: string;
  cancel: string;
  danger?: boolean;
  onConfirm: () => void;
  onClose: () => void;
}) {
  const ref = useRef<HTMLDialogElement>(null);
  useEffect(() => {
    const d = ref.current;
    if (!d) return;
    // jsdom (tests) has no showModal; browsers do.
    if (open && !d.open) {
      if (typeof d.showModal === "function") d.showModal();
      else d.setAttribute("open", "");
    }
    if (!open && d.open) {
      if (typeof d.close === "function") d.close();
      else d.removeAttribute("open");
    }
  }, [open]);
  return (
    <dialog
      ref={ref}
      onClose={onClose}
      onCancel={onClose}
      className="m-auto w-[min(92vw,24rem)] rounded-lg bg-background p-0 text-foreground shadow-xl backdrop:bg-black/40"
    >
      <div className="space-y-4 p-5">
        <p className="text-sm">{text}</p>
        <div className="flex justify-end gap-2">
          <Button variant="outline" size="sm" onClick={onClose}>
            {cancel}
          </Button>
          <Button
            variant={danger ? "destructive" : "default"}
            size="sm"
            onClick={() => {
              onConfirm();
              onClose();
            }}
          >
            {confirm}
          </Button>
        </div>
      </div>
    </dialog>
  );
}
