import { Bell, ExternalLink } from "lucide-react";
import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import { useNotifications } from "@/api/queries";
import { ErrorBox } from "@/components/Feedback";
import { Button } from "@/components/ui/button";
import { Card } from "@/components/ui/card";
import { Pill } from "@/components/ui/pill";
import { CardSkeletons } from "@/components/ui/skeleton";
import { formatDateTime } from "@/lib/format";
import { openExternal } from "@/lib/platform";

const urlRe = /(https?:\/\/[^\s<]+)/g;

/** Alert text comes rendered for Telegram HTML; show it as plain text with links. */
function AlertText({ text }: { text: string }) {
  const plain = text
    .replace(/<\/?b>/g, "")
    .replace(/&lt;/g, "<")
    .replace(/&gt;/g, ">")
    .replace(/&amp;/g, "&");
  const parts = plain.split(urlRe);
  return (
    <p className="whitespace-pre-line break-words text-sm">
      {parts.map((p, i) =>
        urlRe.test(p) ? (
          <button key={i} type="button" className="text-primary underline" onClick={() => openExternal(p)}>
            {p}
          </button>
        ) : (
          <span key={i}>{p}</span>
        ),
      )}
    </p>
  );
}

export function AlertsPage() {
  const { t, i18n } = useTranslation();
  const n = useNotifications();
  return (
    <div className="space-y-4">
      <h1 className="text-xl font-semibold">{t("alerts.title")}</h1>
      {n.isPending && <CardSkeletons />}
      {n.isError && <ErrorBox error={n.error} onRetry={() => void n.refetch()} />}
      {n.data?.items.length === 0 && (
        <div className="space-y-3 rounded-lg bg-card p-6 text-center">
          <Bell className="mx-auto h-8 w-8 text-muted-foreground" aria-hidden />
          <p className="text-sm text-muted-foreground">{t("alerts.empty")}</p>
          <Button asChild variant="outline">
            <Link to="/">{t("watches.emptyCta")}</Link>
          </Button>
        </div>
      )}
      {n.data?.items.map((x) => (
        <Card key={x.id} className="space-y-2">
          <div className="flex items-center justify-between gap-2 text-xs text-muted-foreground">
            <span>{formatDateTime(x.created_at, i18n.language)}</span>
            <span className="flex gap-1">
              <Pill tone={x.kind === "alert" ? "ok" : "muted"}>{t(`alerts.kind.${x.kind}`)}</Pill>
              {x.status !== "sent" && (
                <Pill tone={x.status === "failed" ? "bad" : "warn"}>{t(`alerts.status.${x.status}`)}</Pill>
              )}
            </span>
          </div>
          <AlertText text={x.text} />
          {x.watch_id && (
            <Link
              to={`/watches/${x.watch_id}`}
              className="inline-flex items-center gap-1 text-sm text-primary"
            >
              <ExternalLink className="h-3.5 w-3.5" aria-hidden /> {t("alerts.openWatch")}
            </Link>
          )}
        </Card>
      ))}
    </div>
  );
}
