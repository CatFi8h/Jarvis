// /watches/:id — train info, seat timeline chart, poll freshness, actions.
import { useTranslation } from "react-i18next";
import { useParams } from "react-router";
import { ApiError } from "@/api/client";
import { useHistory, useWatch } from "@/api/queries";
import { Empty, ErrorBox } from "@/components/Feedback";
import { Card } from "@/components/ui/card";
import { Skeleton } from "@/components/ui/skeleton";
import { HistoryChart } from "@/features/watches/HistoryChart";
import { WatchCard } from "@/features/watches/WatchCard";
import { formatDate, relativeTime } from "@/lib/format";

export function WatchDetailPage() {
  const { t, i18n } = useTranslation();
  const id = Number(useParams().id);
  const w = useWatch(id);
  const h = useHistory(id, w.isSuccess);

  if (w.isPending) return <Skeleton className="h-48" />;
  if (w.isError) {
    return w.error instanceof ApiError && w.error.status === 404 ? (
      <Empty>{t("watches.notFound")}</Empty>
    ) : (
      <ErrorBox error={w.error} onRetry={() => void w.refetch()} />
    );
  }

  const x = w.data;
  return (
    <div className="space-y-4">
      <header className="space-y-1">
        <h1 className="text-xl font-semibold">{x.route ?? x.label}</h1>
        <p className="text-sm text-muted-foreground">
          {x.target}
          {x.date ? ` · ${formatDate(x.date, i18n.language)}` : ""}
        </p>
      </header>
      <WatchCard w={x} detail />
      <Card className="space-y-2">
        <div className="flex items-baseline justify-between gap-2">
          <h2 className="font-medium">{t("detail.chartTitle")}</h2>
          {h.data?.last_polled_at && (
            <span className="text-xs text-muted-foreground">
              {t("watches.checked", { when: relativeTime(h.data.last_polled_at, i18n.language) })}
            </span>
          )}
        </div>
        {h.isPending && <Skeleton className="h-64" />}
        {h.isError && <ErrorBox error={h.error} onRetry={() => void h.refetch()} />}
        {h.data && h.data.series.length === 0 && <Empty>{t("detail.noHistory")}</Empty>}
        {h.data && h.data.series.length > 0 && <HistoryChart history={h.data} />}
      </Card>
    </div>
  );
}
