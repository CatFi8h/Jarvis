// Watches: filters (status, provider, date, user) and audited bulk cancel.
import { useState } from "react";
import { useTranslation } from "react-i18next";
import type { Schemas } from "@/api/client";
import { ErrorBox } from "@/components/Feedback";
import { Button } from "@/components/ui/button";
import { ConfirmDialog } from "@/components/ui/dialog";
import { Pill } from "@/components/ui/pill";
import { Skeleton } from "@/components/ui/skeleton";
import { useToast } from "@/components/ui/toast";
import { statusOf } from "@/features/watches/WatchCard";
import { formatDate, formatDateTime } from "@/lib/format";
import { useAdminWatches, useCancelWatches, type WatchFilter } from "./api";
import { Filters, flat, Input, Label, LoadMore, PageTitle, Select, Table, type Column } from "./ui";

type Watch = Schemas["Watch"];
const statuses = ["active", "paused", "expired", "cancelled"] as const;

export function AdminWatchesPage() {
  const { t, i18n } = useTranslation();
  const [f, setF] = useState<WatchFilter>({ status: "active" });
  const [userText, setUserText] = useState("");
  const watches = useAdminWatches(f);
  const cancel = useCancelWatches();
  const toast = useToast();
  const [sel, setSel] = useState<Set<number>>(new Set());
  const [reason, setReason] = useState("");
  const [confirm, setConfirm] = useState(false);
  const rows = flat(watches.data?.pages);
  const live = (w: Watch) => w.status === "active" || w.status === "paused";
  const selectable = rows.filter(live);
  const allSelected = selectable.length > 0 && selectable.every((w) => sel.has(w.id));

  const toggle = (id: number) =>
    setSel((s) => {
      const n = new Set(s);
      if (n.has(id)) n.delete(id);
      else n.add(id);
      return n;
    });

  const columns: Column<Watch>[] = [
    {
      key: "sel",
      header: "",
      cell: (w) =>
        live(w) ? (
          <input
            type="checkbox"
            aria-label={t("admin.watches.select", { id: w.id })}
            checked={sel.has(w.id)}
            onChange={() => toggle(w.id)}
            onClick={(e) => e.stopPropagation()}
          />
        ) : null,
    },
    { key: "id", header: "#", cell: (w) => <span className="tabular-nums">{w.id}</span> },
    {
      key: "user",
      header: t("admin.users.telegramId"),
      cell: (w) => <span className="tabular-nums">{w.telegram_id ?? "—"}</span>,
    },
    { key: "provider", header: t("admin.watches.provider"), cell: (w) => w.provider },
    { key: "route", header: t("admin.watches.route"), cell: (w) => w.route ?? w.label },
    {
      key: "date",
      header: t("admin.watches.date"),
      cell: (w) => (w.date ? formatDate(w.date, i18n.language) : "—"),
    },
    { key: "target", header: t("admin.watches.train"), cell: (w) => w.target ?? "—" },
    {
      key: "status",
      header: t("admin.watches.status"),
      cell: (w) => <Pill tone={statusOf(w).tone}>{t(statusOf(w).key)}</Pill>,
    },
    {
      key: "created",
      header: t("admin.users.created"),
      cell: (w) => formatDateTime(w.created_at, i18n.language),
    },
  ];

  return (
    <div className="space-y-4">
      <PageTitle>{t("admin.nav.watches")}</PageTitle>
      <Filters>
        <Label text={t("admin.watches.status")}>
          <Select
            value={f.status ?? ""}
            onChange={(e) => {
              setSel(new Set());
              setF({ ...f, status: (e.target.value || undefined) as WatchFilter["status"] });
            }}
          >
            <option value="">{t("admin.all")}</option>
            {statuses.map((s) => (
              <option key={s} value={s}>
                {t(`watches.status.${s === "active" ? "watching" : s}`)}
              </option>
            ))}
          </Select>
        </Label>
        <Label text={t("admin.watches.provider")}>
          <Select
            value={f.provider ?? ""}
            onChange={(e) => setF({ ...f, provider: e.target.value || undefined })}
          >
            <option value="">{t("admin.all")}</option>
            <option value="gr">gr</option>
            <option value="nike">nike</option>
          </Select>
        </Label>
        <Label text={t("admin.watches.date")}>
          <Input
            type="date"
            value={f.date ?? ""}
            onChange={(e) => setF({ ...f, date: e.target.value || undefined })}
          />
        </Label>
        <Label text={t("admin.watches.userId")}>
          <Input
            inputMode="numeric"
            value={userText}
            className="w-28"
            onChange={(e) => {
              const v = e.target.value.replace(/\D/g, "");
              setUserText(v);
              setF({ ...f, user_id: v ? Number(v) : undefined });
            }}
          />
        </Label>
      </Filters>

      <div className="flex flex-wrap items-center gap-2 text-sm">
        <label className="flex items-center gap-2">
          <input
            type="checkbox"
            checked={allSelected}
            disabled={selectable.length === 0}
            onChange={() => setSel(allSelected ? new Set() : new Set(selectable.map((w) => w.id)))}
          />
          {t("admin.watches.selectAll")}
        </label>
        <span className="text-muted-foreground">{t("admin.watches.selected", { count: sel.size })}</span>
        <Input
          value={reason}
          placeholder={t("admin.users.reason")}
          onChange={(e) => setReason(e.target.value)}
          className="w-56"
        />
        <Button
          size="sm"
          variant="destructive"
          disabled={sel.size === 0 || cancel.isPending}
          onClick={() => setConfirm(true)}
        >
          {t("admin.watches.cancel")}
        </Button>
      </div>

      {watches.isError && <ErrorBox error={watches.error} onRetry={() => void watches.refetch()} />}
      {watches.isPending ? (
        <Skeleton className="h-64" />
      ) : (
        <Table rows={rows} columns={columns} rowKey={(w) => w.id} empty={t("admin.empty")} />
      )}
      <LoadMore
        hasNext={watches.hasNextPage}
        loading={watches.isFetchingNextPage}
        onClick={() => void watches.fetchNextPage()}
      />

      <ConfirmDialog
        open={confirm}
        danger
        text={t("admin.watches.confirm", { count: sel.size })}
        confirm={t("admin.watches.cancel")}
        cancel={t("common.cancel")}
        onClose={() => setConfirm(false)}
        onConfirm={() =>
          cancel.mutate(
            { ids: [...sel], ...(reason ? { reason } : {}) },
            {
              onSuccess: (r) => {
                toast(t("admin.watches.done", { count: r.cancelled.length }), "success");
                setSel(new Set());
              },
            },
          )
        }
      />
    </div>
  );
}
