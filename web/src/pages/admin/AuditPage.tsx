// Audit log: who did what, filterable by actor and action prefix.
import { useDeferredValue, useState } from "react";
import { useTranslation } from "react-i18next";
import type { Schemas } from "@/api/client";
import { ErrorBox } from "@/components/Feedback";
import { Skeleton } from "@/components/ui/skeleton";
import { formatDateTime } from "@/lib/format";
import { useAudit } from "./api";
import { Filters, flat, Input, Label, LoadMore, PageTitle, Select, Table, type Column } from "./ui";

type Entry = Schemas["AuditEntry"];
const actions = ["user.", "settings.", "watch.", "broadcast.", "auth."];

export function AuditPage() {
  const { t, i18n } = useTranslation();
  const [actorText, setActorText] = useState("");
  const [action, setAction] = useState("");
  const actor = useDeferredValue(actorText);
  const audit = useAudit({ ...(actor ? { actor: Number(actor) } : {}), ...(action ? { action } : {}) });
  const rows = flat(audit.data?.pages);

  const columns: Column<Entry>[] = [
    { key: "at", header: t("admin.audit.at"), cell: (a) => formatDateTime(a.at, i18n.language) },
    {
      key: "actor",
      header: t("admin.audit.actor"),
      cell: (a) =>
        a.actor_user_id ? `${a.actor_name ?? ""} #${String(a.actor_user_id)}` : t("admin.settings.system"),
    },
    {
      key: "action",
      header: t("admin.audit.action"),
      cell: (a) => <code className="text-xs">{a.action}</code>,
    },
    {
      key: "entity",
      header: t("admin.audit.entity"),
      cell: (a) => <code className="text-xs">{a.entity}</code>,
    },
    {
      key: "data",
      header: t("admin.audit.data"),
      cell: (a) => (
        <code className="block max-w-md truncate text-xs text-muted-foreground">
          {JSON.stringify(a.data)}
        </code>
      ),
    },
  ];

  return (
    <div className="space-y-4">
      <PageTitle>{t("admin.nav.audit")}</PageTitle>
      <Filters>
        <Label text={t("admin.audit.actorId")}>
          <Input
            inputMode="numeric"
            value={actorText}
            className="w-28"
            onChange={(e) => setActorText(e.target.value.replace(/\D/g, ""))}
          />
        </Label>
        <Label text={t("admin.audit.action")}>
          <Select value={action} onChange={(e) => setAction(e.target.value)}>
            <option value="">{t("admin.all")}</option>
            {actions.map((a) => (
              <option key={a} value={a}>
                {a}*
              </option>
            ))}
          </Select>
        </Label>
      </Filters>
      {audit.isError && <ErrorBox error={audit.error} onRetry={() => void audit.refetch()} />}
      {audit.isPending ? (
        <Skeleton className="h-64" />
      ) : (
        <Table rows={rows} columns={columns} rowKey={(a) => a.id} empty={t("admin.empty")} />
      )}
      <LoadMore
        hasNext={audit.hasNextPage}
        loading={audit.isFetchingNextPage}
        onClick={() => void audit.fetchNextPage()}
      />
    </div>
  );
}
