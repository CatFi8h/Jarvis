import { Search } from "lucide-react";
import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import type { Schemas } from "@/api/client";
import { useMe, useWatches } from "@/api/queries";
import { ErrorBox } from "@/components/Feedback";
import { Button } from "@/components/ui/button";
import { CardSkeletons } from "@/components/ui/skeleton";
import { WatchCard } from "@/features/watches/WatchCard";
import { formatDate } from "@/lib/format";

type Watch = Schemas["Watch"];

function groupByDate(items: Watch[]): [string, Watch[]][] {
  const groups = new Map<string, Watch[]>();
  for (const w of items) {
    const k = w.date ?? w.expires_on ?? "";
    groups.set(k, [...(groups.get(k) ?? []), w]);
  }
  return [...groups.entries()].sort(([a], [b]) => a.localeCompare(b));
}

export function WatchesPage() {
  const { t, i18n } = useTranslation();
  const me = useMe();
  const watches = useWatches();
  const expired = useWatches("expired");

  const quota = me.data?.quota;
  return (
    <div className="space-y-5">
      <div className="flex items-center justify-between gap-2">
        <h1 className="text-xl font-semibold">{t("watches.title")}</h1>
        {quota && (
          <span className="text-sm text-muted-foreground" aria-label={t("watches.quotaLabel")}>
            {t("watches.quota", { used: quota.active_watches, max: quota.max_active_watches })}
          </span>
        )}
      </div>

      {watches.isPending && <CardSkeletons />}
      {watches.isError && <ErrorBox error={watches.error} onRetry={() => void watches.refetch()} />}
      {watches.data?.items.length === 0 && (
        <div className="space-y-3 rounded-lg bg-card p-6 text-center">
          <p className="text-sm text-muted-foreground">{t("watches.empty")}</p>
          <Button asChild>
            <Link to="/">
              <Search className="h-4 w-4" aria-hidden /> {t("watches.emptyCta")}
            </Link>
          </Button>
        </div>
      )}
      {watches.data &&
        groupByDate(watches.data.items).map(([date, items]) => (
          <section key={date} className="space-y-3">
            {date && (
              <h2 className="text-sm font-medium text-muted-foreground">{formatDate(date, i18n.language)}</h2>
            )}
            {items.map((w) => (
              <WatchCard key={w.id} w={w} />
            ))}
          </section>
        ))}

      {expired.data && expired.data.items.length > 0 && (
        <details className="space-y-3">
          <summary className="cursor-pointer text-sm text-muted-foreground">
            {t("watches.expiredSection", { count: expired.data.items.length })}
          </summary>
          <div className="mt-3 space-y-3">
            {expired.data.items.map((w) => (
              <WatchCard key={w.id} w={w} />
            ))}
          </div>
        </details>
      )}
    </div>
  );
}
