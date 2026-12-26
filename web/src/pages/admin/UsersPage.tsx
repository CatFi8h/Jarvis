// Users: search + server-side pages; row drawer with their watches and
// notifications, and audited moderation actions behind a confirm dialog.
import { useDeferredValue, useState } from "react";
import { useTranslation } from "react-i18next";
import { ApiError, type Schemas } from "@/api/client";
import { useMe } from "@/api/queries";
import { ErrorBox } from "@/components/Feedback";
import { Button } from "@/components/ui/button";
import { ConfirmDialog } from "@/components/ui/dialog";
import { Pill } from "@/components/ui/pill";
import { Skeleton } from "@/components/ui/skeleton";
import { useToast } from "@/components/ui/toast";
import { formatDateTime, relativeTime } from "@/lib/format";
import { statusOf } from "@/features/watches/WatchCard";
import { useAdminUsers, useAdminWatches, usePatchUser, useUserNotifications } from "./api";
import { Drawer, Filters, flat, Input, Label, LoadMore, PageTitle, Table, type Column } from "./ui";

type User = Schemas["AdminUser"];

export function userName(u: { username?: string | null; first_name?: string | null; telegram_id: number }) {
  return u.username ? `@${u.username}` : (u.first_name ?? String(u.telegram_id));
}

export function UsersPage() {
  const { t, i18n } = useTranslation();
  const [q, setQ] = useState("");
  const query = useDeferredValue(q.trim());
  const users = useAdminUsers({ q: query });
  const [open, setOpen] = useState<User>();
  const rows = flat(users.data?.pages);

  const columns: Column<User>[] = [
    {
      key: "tg",
      header: t("admin.users.telegramId"),
      cell: (u) => <span className="tabular-nums">{u.telegram_id}</span>,
    },
    { key: "name", header: t("admin.users.name"), cell: (u) => userName(u) },
    { key: "lang", header: t("admin.users.lang"), cell: (u) => u.lang },
    { key: "plan", header: t("admin.users.plan"), cell: (u) => u.plan },
    {
      key: "role",
      header: t("admin.users.role"),
      cell: (u) => (u.role === "admin" ? <Pill tone="info">admin</Pill> : "user"),
    },
    {
      key: "watches",
      header: t("admin.users.watches"),
      cell: (u) => u.active_watches,
      className: "text-right tabular-nums",
    },
    {
      key: "created",
      header: t("admin.users.created"),
      cell: (u) => formatDateTime(u.created_at, i18n.language),
    },
    {
      key: "seen",
      header: t("admin.users.lastSeen"),
      cell: (u) => (u.last_seen_at ? relativeTime(u.last_seen_at, i18n.language) : "—"),
    },
    {
      key: "flags",
      header: t("admin.users.flags"),
      cell: (u) => (
        <span className="flex gap-1">
          {u.banned_at && <Pill tone="bad">{t("admin.users.banned")}</Pill>}
          {u.blocked_bot_at && <Pill tone="warn">{t("admin.users.blockedBot")}</Pill>}
        </span>
      ),
    },
  ];

  return (
    <div className="space-y-4">
      <PageTitle>{t("admin.nav.users")}</PageTitle>
      <Filters>
        <Label text={t("admin.users.search")}>
          <Input
            type="search"
            value={q}
            placeholder={t("admin.users.searchHint")}
            onChange={(e) => setQ(e.target.value)}
            className="w-72"
          />
        </Label>
      </Filters>
      {users.isError && <ErrorBox error={users.error} onRetry={() => void users.refetch()} />}
      {users.isPending ? (
        <Skeleton className="h-64" />
      ) : (
        <Table
          rows={rows}
          columns={columns}
          rowKey={(u) => u.id}
          onRowClick={setOpen}
          empty={t("admin.empty")}
        />
      )}
      <LoadMore
        hasNext={users.hasNextPage}
        loading={users.isFetchingNextPage}
        onClick={() => void users.fetchNextPage()}
      />
      <Drawer open={!!open} title={open ? userName(open) : ""} onClose={() => setOpen(undefined)}>
        {open && <UserDetail u={rows.find((r) => r.id === open.id) ?? open} />}
      </Drawer>
    </div>
  );
}

type Action = { kind: "ban" | "unban" | "promote" | "demote"; patch: Schemas["AdminUserPatch"] };

function UserDetail({ u }: { u: User }) {
  const { t, i18n } = useTranslation();
  const me = useMe();
  const patch = usePatchUser();
  const toast = useToast();
  const watches = useAdminWatches({ user_id: u.id });
  const notes = useUserNotifications(u.id);
  const [reason, setReason] = useState("");
  const [action, setAction] = useState<Action>();
  const self = me.data?.id === u.id;

  const actions: Action[] = [
    u.banned_at
      ? { kind: "unban", patch: { banned: false } }
      : { kind: "ban", patch: { banned: true, reason } },
    u.role === "admin"
      ? { kind: "demote", patch: { role: "user" } }
      : { kind: "promote", patch: { role: "admin" } },
  ];

  return (
    <div className="space-y-5 text-sm">
      <dl className="grid grid-cols-[auto_1fr] gap-x-4 gap-y-1">
        <dt className="text-muted-foreground">{t("admin.users.telegramId")}</dt>
        <dd className="tabular-nums">{u.telegram_id}</dd>
        <dt className="text-muted-foreground">{t("admin.users.role")}</dt>
        <dd>{u.role}</dd>
        <dt className="text-muted-foreground">{t("admin.users.plan")}</dt>
        <dd>{u.plan}</dd>
        <dt className="text-muted-foreground">{t("admin.users.lang")}</dt>
        <dd>{u.lang}</dd>
        <dt className="text-muted-foreground">{t("admin.users.created")}</dt>
        <dd>{formatDateTime(u.created_at, i18n.language)}</dd>
        {u.banned_at && (
          <>
            <dt className="text-muted-foreground">{t("admin.users.banned")}</dt>
            <dd>{formatDateTime(u.banned_at, i18n.language)}</dd>
          </>
        )}
        {u.blocked_bot_at && (
          <>
            <dt className="text-muted-foreground">{t("admin.users.blockedBot")}</dt>
            <dd>{formatDateTime(u.blocked_bot_at, i18n.language)}</dd>
          </>
        )}
      </dl>

      {!self && (
        <section className="space-y-2">
          <h3 className="font-medium">{t("admin.users.actions")}</h3>
          {!u.banned_at && (
            <Label text={t("admin.users.reason")}>
              <Input value={reason} onChange={(e) => setReason(e.target.value)} maxLength={200} />
            </Label>
          )}
          <div className="flex flex-wrap gap-2">
            {actions.map((a) => (
              <Button
                key={a.kind}
                size="sm"
                variant={a.kind === "ban" ? "destructive" : "outline"}
                disabled={patch.isPending}
                onClick={() => setAction(a.kind === "ban" ? { ...a, patch: { banned: true, reason } } : a)}
              >
                {t(`admin.users.do.${a.kind}`)}
              </Button>
            ))}
          </div>
          {patch.error && (
            <p role="alert" className="text-destructive">
              {patch.error instanceof ApiError ? patch.error.message : String(patch.error)}
            </p>
          )}
        </section>
      )}

      <section className="space-y-2">
        <h3 className="font-medium">{t("admin.users.theirWatches")}</h3>
        {watches.isPending ? (
          <Skeleton className="h-16" />
        ) : (
          <ul className="space-y-1">
            {flat(watches.data?.pages).map((w) => (
              <li key={w.id} className="flex items-center justify-between gap-2">
                <span className="min-w-0 truncate">
                  #{w.id} {w.route ?? w.label} {w.date ?? ""} {w.target ?? ""}
                </span>
                <Pill tone={statusOf(w).tone}>{t(statusOf(w).key)}</Pill>
              </li>
            ))}
            {flat(watches.data?.pages).length === 0 && (
              <li className="text-muted-foreground">{t("admin.empty")}</li>
            )}
          </ul>
        )}
      </section>

      <section className="space-y-2">
        <h3 className="font-medium">{t("admin.users.theirNotifications")}</h3>
        {notes.isPending ? (
          <Skeleton className="h-16" />
        ) : (
          <ul className="space-y-2">
            {notes.data?.items.map((n) => (
              <li key={n.id} className="rounded-md bg-muted/50 p-2">
                <p className="text-xs text-muted-foreground">
                  {formatDateTime(n.created_at, i18n.language)} · {n.kind} · {n.status}
                </p>
                <p className="whitespace-pre-line break-words">{n.text.replace(/<\/?b>/g, "")}</p>
              </li>
            ))}
            {notes.data?.items.length === 0 && <li className="text-muted-foreground">{t("admin.empty")}</li>}
          </ul>
        )}
      </section>

      <ConfirmDialog
        open={!!action}
        danger={action?.kind === "ban" || action?.kind === "demote"}
        text={action ? t(`admin.users.confirm.${action.kind}`, { name: userName(u) }) : ""}
        confirm={action ? t(`admin.users.do.${action.kind}`) : ""}
        cancel={t("common.cancel")}
        onClose={() => setAction(undefined)}
        onConfirm={() => {
          if (!action) return;
          patch.mutate(
            { id: u.id, patch: action.patch },
            { onSuccess: () => toast(t("admin.saved"), "success") },
          );
        }}
      />
    </div>
  );
}
