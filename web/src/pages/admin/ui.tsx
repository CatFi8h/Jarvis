// Small building blocks shared by the admin pages.
import { ArrowDownRight, ArrowUpRight, X } from "lucide-react";
import { useEffect, useRef, type ComponentProps, type ReactNode } from "react";
import { useTranslation } from "react-i18next";
import { Button } from "@/components/ui/button";
import { Card } from "@/components/ui/card";
import { cn } from "@/lib/utils";

export function PageTitle({ children, actions }: { children: ReactNode; actions?: ReactNode }) {
  return (
    <div className="flex flex-wrap items-center justify-between gap-2">
      <h1 className="text-xl font-semibold">{children}</h1>
      {actions}
    </div>
  );
}

const field =
  "h-9 rounded-md border border-border bg-background px-3 text-sm outline-none focus-visible:ring-2 focus-visible:ring-ring";

export function Input({ className, ...props }: ComponentProps<"input">) {
  return <input className={cn(field, className)} {...props} />;
}

export function Select({ className, ...props }: ComponentProps<"select">) {
  return <select className={cn(field, "pr-8", className)} {...props} />;
}

export function Label({ text, children }: { text: string; children: ReactNode }) {
  return (
    <label className="flex flex-col gap-1 text-xs text-muted-foreground">
      {text}
      {children}
    </label>
  );
}

export function Filters({ children }: { children: ReactNode }) {
  return <div className="flex flex-wrap items-end gap-3">{children}</div>;
}

export interface Column<T> {
  key: string;
  header: string;
  cell: (row: T) => ReactNode;
  className?: string;
}

/** Table scrolls horizontally on narrow screens instead of breaking layout. */
export function Table<T>({
  rows,
  columns,
  rowKey,
  onRowClick,
  empty,
}: {
  rows: T[];
  columns: Column<T>[];
  rowKey: (r: T) => string | number;
  onRowClick?: (r: T) => void;
  empty: string;
}) {
  return (
    <div className="overflow-x-auto rounded-lg border border-border">
      <table className="w-full min-w-max text-left text-sm">
        <thead className="bg-muted/60 text-xs text-muted-foreground">
          <tr>
            {columns.map((c) => (
              <th key={c.key} scope="col" className={cn("px-3 py-2 font-medium", c.className)}>
                {c.header}
              </th>
            ))}
          </tr>
        </thead>
        <tbody>
          {rows.length === 0 && (
            <tr>
              <td colSpan={columns.length} className="px-3 py-6 text-center text-muted-foreground">
                {empty}
              </td>
            </tr>
          )}
          {rows.map((r) => (
            <tr
              key={rowKey(r)}
              onClick={onRowClick ? () => onRowClick(r) : undefined}
              className={cn("border-t border-border", onRowClick && "cursor-pointer hover:bg-muted/40")}
            >
              {columns.map((c) => (
                <td key={c.key} className={cn("px-3 py-2 align-top", c.className)}>
                  {c.cell(r)}
                </td>
              ))}
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}

export function LoadMore({
  hasNext,
  loading,
  onClick,
}: {
  hasNext: boolean;
  loading: boolean;
  onClick: () => void;
}) {
  const { t } = useTranslation();
  if (!hasNext) return null;
  return (
    <div className="flex justify-center">
      <Button variant="outline" size="sm" disabled={loading} onClick={onClick}>
        {loading ? t("common.loading") : t("admin.loadMore")}
      </Button>
    </div>
  );
}

/** Drawer is a side sheet (native <dialog>) for row details. */
export function Drawer({
  open,
  title,
  onClose,
  children,
}: {
  open: boolean;
  title: string;
  onClose: () => void;
  children: ReactNode;
}) {
  const ref = useRef<HTMLDialogElement>(null);
  const { t } = useTranslation();
  useEffect(() => {
    const d = ref.current;
    if (!d) return;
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
      aria-label={title}
      className="m-0 ml-auto h-dvh max-h-none w-[min(100vw,32rem)] max-w-none overflow-y-auto bg-background p-0 text-foreground shadow-2xl backdrop:bg-black/40"
    >
      {open && (
        <div className="space-y-4 p-5">
          <div className="flex items-center justify-between gap-2">
            <h2 className="text-lg font-semibold">{title}</h2>
            <Button variant="ghost" size="icon" aria-label={t("admin.close")} onClick={onClose}>
              <X className="h-5 w-5" />
            </Button>
          </div>
          {children}
        </div>
      )}
    </dialog>
  );
}

/** KpiTile: value with the change against a week earlier (prev null = no history). */
export function KpiTile({ label, value, prev }: { label: string; value: number; prev: number | null }) {
  const { t, i18n } = useTranslation();
  const nf = new Intl.NumberFormat(i18n.language);
  let delta: ReactNode = <span className="text-muted-foreground">{t("admin.noHistory")}</span>;
  if (prev !== null) {
    const diff = value - prev;
    const pct = prev === 0 ? null : Math.round((diff / prev) * 100);
    const up = diff >= 0;
    const Icon = up ? ArrowUpRight : ArrowDownRight;
    delta = (
      <span
        className={cn(
          "inline-flex items-center gap-0.5",
          diff === 0 ? "text-muted-foreground" : up ? "text-success" : "text-destructive",
        )}
      >
        <Icon className="h-3.5 w-3.5" aria-hidden />
        {diff > 0 ? "+" : ""}
        {nf.format(diff)}
        {pct !== null && ` (${pct > 0 ? "+" : ""}${String(pct)}%)`} {t("admin.vsLastWeek")}
      </span>
    );
  }
  return (
    <Card className="space-y-1">
      <p className="text-xs text-muted-foreground">{label}</p>
      <p className="text-2xl font-semibold tabular-nums">{nf.format(value)}</p>
      <p className="text-xs">{delta}</p>
    </Card>
  );
}

/** Pages flattens infinite-query pages. */
export function flat<T>(pages: { items: T[] }[] | undefined): T[] {
  return pages?.flatMap((p) => p.items) ?? [];
}
