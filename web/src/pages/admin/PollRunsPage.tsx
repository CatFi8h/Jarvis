// Poll runs: recent runs with filters, and the most frequent errors (24 h).
import { useState } from "react";
import { useTranslation } from "react-i18next";
import type { Schemas } from "@/api/client";
import { ErrorBox } from "@/components/Feedback";
import { Card } from "@/components/ui/card";
import { Pill } from "@/components/ui/pill";
import { Skeleton } from "@/components/ui/skeleton";
import { formatDateTime, relativeTime } from "@/lib/format";
import { usePollErrors, usePollRuns, type PollFilter } from "./api";
import { Filters, flat, Input, Label, LoadMore, PageTitle, Select, Table, type Column } from "./ui";

type Run = Schemas["PollRun"];

export function PollRunsPage() {
  const { t, i18n } = useTranslation();
  const [f, setF] = useState<PollFilter>({});
  const runs = usePollRuns(f);
  const errors = usePollErrors(24);
  const rows = flat(runs.data?.pages);

  const columns: Column<Run>[] = [
    { key: "at", header: t("admin.polls.at"), cell: (r) => formatDateTime(r.started_at, i18n.language) },
    { key: "provider", header: t("admin.watches.provider"), cell: (r) => r.provider },
    {
      key: "target",
      header: t("admin.polls.target"),
      cell: (r) => <code className="text-xs">{r.target_key}</code>,
    },
    {
      key: "ok",
      header: t("admin.polls.result"),
      cell: (r) => <Pill tone={r.ok ? "ok" : "bad"}>{r.ok ? "OK" : (r.http_status ?? "ERR")}</Pill>,
    },
    { key: "ms", header: "ms", cell: (r) => r.duration_ms, className: "text-right tabular-nums" },
    {
      key: "err",
      header: t("admin.polls.error"),
      cell: (r) => <span className="text-xs text-muted-foreground">{r.error ?? ""}</span>,
    },
  ];

  return (
    <div className="space-y-4">
      <PageTitle>{t("admin.nav.polls")}</PageTitle>
      <Card className="space-y-2">
        <h2 className="font-medium">{t("admin.polls.topErrors")}</h2>
        {errors.isPending && <Skeleton className="h-16" />}
        {errors.isError && <ErrorBox error={errors.error} />}
        {errors.data?.items.length === 0 && (
          <p className="text-sm text-muted-foreground">{t("admin.polls.noErrors")}</p>
        )}
        <ul className="space-y-1 text-sm">
          {errors.data?.items.map((g) => (
            <li key={`${g.provider}:${g.error}`} className="flex flex-wrap items-baseline gap-x-3">
              <span className="w-12 font-semibold tabular-nums">{g.count}×</span>
              <span className="uppercase text-muted-foreground">{g.provider}</span>
              <span className="min-w-0 flex-1 break-words">{g.error || "—"}</span>
              <span className="text-xs text-muted-foreground">{relativeTime(g.last_at, i18n.language)}</span>
            </li>
          ))}
        </ul>
      </Card>
      <Filters>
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
        <Label text={t("admin.polls.result")}>
          <Select
            value={f.ok === undefined ? "" : String(f.ok)}
            onChange={(e) =>
              setF({ ...f, ok: e.target.value === "" ? undefined : e.target.value === "true" })
            }
          >
            <option value="">{t("admin.all")}</option>
            <option value="true">OK</option>
            <option value="false">{t("admin.polls.failed")}</option>
          </Select>
        </Label>
        <Label text={t("admin.polls.target")}>
          <Input
            value={f.target ?? ""}
            placeholder="56014-57151-2027-01-15"
            onChange={(e) => setF({ ...f, target: e.target.value.trim() || undefined })}
            className="w-64"
          />
        </Label>
      </Filters>
      {runs.isError && <ErrorBox error={runs.error} onRetry={() => void runs.refetch()} />}
      {runs.isPending ? (
        <Skeleton className="h-64" />
      ) : (
        <Table rows={rows} columns={columns} rowKey={(r) => r.id} empty={t("admin.empty")} />
      )}
      <LoadMore
        hasNext={runs.hasNextPage}
        loading={runs.isFetchingNextPage}
        onClick={() => void runs.fetchNextPage()}
      />
    </div>
  );
}
