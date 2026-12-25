import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import type { Schemas } from "@/api/client";
import { useCheckWatch, useDeleteWatch, useWatches } from "@/api/queries";
import { Empty, ErrorBox, Loading } from "@/components/Feedback";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardMeta, CardTitle } from "@/components/ui/card";
import { formatDate } from "@/lib/format";
import { haptic, openExternal } from "@/lib/platform";

export function WatchesPage() {
  const { t } = useTranslation();
  const watches = useWatches("active");

  return (
    <div className="space-y-3">
      <h1 className="text-xl font-semibold">{t("watches.title")}</h1>
      {watches.isPending && <Loading />}
      {watches.isError && <ErrorBox error={watches.error} onRetry={() => void watches.refetch()} />}
      {watches.data?.items.length === 0 && <Empty>{t("watches.empty")}</Empty>}
      {watches.data?.items.map((w) => (
        <WatchCard key={w.id} w={w} />
      ))}
    </div>
  );
}

export function WatchCard({ w }: { w: Schemas["Watch"] }) {
  const { t, i18n } = useTranslation();
  const check = useCheckWatch();
  const del = useDeleteWatch();
  const title = w.route ? `${w.route} · ${w.date ? formatDate(w.date, i18n.language) : ""}` : w.label;

  return (
    <Card className="space-y-2">
      <div className="flex items-start justify-between gap-2">
        <Link to={`/watches/${w.id}`} className="min-w-0">
          <CardTitle>{title}</CardTitle>
          {w.target && <CardMeta>{w.target}</CardMeta>}
        </Link>
        {w.available && <Badge>{t("watches.seats")}</Badge>}
      </div>
      <p className={w.available ? "text-sm text-success" : "text-sm text-muted-foreground"}>
        {w.last_result}
      </p>
      <div className="flex flex-wrap gap-2">
        {w.available && w.book_url && (
          <Button size="sm" onClick={() => openExternal(w.book_url ?? "")}>
            {t("watches.book")}
          </Button>
        )}
        <Button size="sm" variant="secondary" disabled={check.isPending} onClick={() => check.mutate(w.id)}>
          {t("watches.check")}
        </Button>
        <Button
          size="sm"
          variant="outline"
          disabled={del.isPending}
          onClick={() => {
            if (
              window.confirm(t("watches.confirmStop", { target: w.target ?? w.label, date: w.date ?? "" }))
            ) {
              del.mutate(w.id, { onSuccess: () => haptic.success() });
            }
          }}
        >
          {t("watches.stop")}
        </Button>
      </div>
      {check.isError && <p className="text-xs text-destructive">{check.error.message}</p>}
    </Card>
  );
}
