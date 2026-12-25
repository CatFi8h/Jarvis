// Search: direction → date → trains → Watch (minimal port of the old Mini App;
// T09 polishes it).
import { useState } from "react";
import { useTranslation } from "react-i18next";
import { ApiError } from "@/api/client";
import { useCreateWatch, useMeta, useTrains } from "@/api/queries";
import { ErrorBox, Loading } from "@/components/Feedback";
import { Button } from "@/components/ui/button";
import { Card, CardMeta, CardTitle } from "@/components/ui/card";
import { addDays, formatDate, tbilisiToday } from "@/lib/format";
import { haptic } from "@/lib/platform";

export function SearchPage() {
  const { t, i18n } = useTranslation();
  const meta = useMeta();
  const [dir, setDir] = useState<string>();
  const [date, setDate] = useState<string>();
  const [notice, setNotice] = useState<string>();

  if (meta.isPending) return <Loading />;
  if (meta.isError) return <ErrorBox error={meta.error} onRetry={() => void meta.refetch()} />;

  const today = tbilisiToday();
  const days = Array.from({ length: 30 }, (_, i) => addDays(today, i)).filter((d) => d <= meta.data.max_date);

  return (
    <div className="space-y-5">
      <h1 className="text-xl font-semibold">{t("search.title")}</h1>
      <div className="grid grid-cols-2 gap-2">
        {meta.data.directions.map((d) => (
          <Button
            key={d.token}
            variant={dir === d.token ? "default" : "secondary"}
            onClick={() => setDir(d.token)}
          >
            {d.from} → {d.to}
          </Button>
        ))}
      </div>
      {dir && (
        <section className="space-y-2">
          <h2 className="text-sm font-medium text-muted-foreground">{t("search.pickDate")}</h2>
          <div className="flex gap-2 overflow-x-auto pb-1">
            {days.map((d, i) => (
              <Button
                key={d}
                size="sm"
                variant={date === d ? "default" : "outline"}
                onClick={() => setDate(d)}
                className="shrink-0"
              >
                {i === 0 ? t("search.today") : i === 1 ? t("search.tomorrow") : formatDate(d, i18n.language)}
              </Button>
            ))}
          </div>
        </section>
      )}
      {notice && <p className="rounded-md bg-accent p-3 text-sm">{notice}</p>}
      {dir && date && <TrainList dir={dir} date={date} onNotice={setNotice} />}
    </div>
  );
}

function TrainList({ dir, date, onNotice }: { dir: string; date: string; onNotice: (s: string) => void }) {
  const { t, i18n } = useTranslation();
  const trains = useTrains(dir, date);
  const create = useCreateWatch();

  if (trains.isPending) return <Loading />;
  if (trains.isError) return <ErrorBox error={trains.error} onRetry={() => void trains.refetch()} />;

  return (
    <section className="space-y-2">
      <h2 className="text-sm font-medium text-muted-foreground">
        {t("search.trains", { date: formatDate(date, i18n.language) })}
      </h2>
      {trains.data.trains.length === 0 && (
        <p className="text-sm text-muted-foreground">{t("search.noTrains")}</p>
      )}
      {trains.data.trains.map((tr) => (
        <Card key={tr.number} className="flex items-center justify-between gap-3">
          <div className="min-w-0">
            <CardTitle>
              N{tr.number} · {tr.dep_time}
              {tr.arr_time ? ` → ${tr.arr_time}` : ""}
            </CardTitle>
            <CardMeta>
              {!tr.seats_known
                ? t("search.seatsUnknown")
                : tr.total_seats > 0
                  ? t("search.seats", { count: tr.total_seats })
                  : t("search.soldOut")}
              {tr.origin ? ` · ${t("search.from", { origin: tr.origin })}` : ""}
            </CardMeta>
          </div>
          <Button
            size="sm"
            variant={tr.watched ? "secondary" : "default"}
            disabled={tr.watched || create.isPending}
            onClick={() =>
              create.mutate(
                {
                  provider: "gr",
                  params: { dir, date, train_number: String(tr.number), dep_time: tr.dep_time },
                },
                {
                  onSuccess: (w) => {
                    haptic.success();
                    onNotice(w.available ? t("search.startedAvailable") : t("search.started"));
                  },
                  onError: (e) => {
                    haptic.error();
                    onNotice(e instanceof ApiError ? e.message : String(e));
                  },
                },
              )
            }
          >
            {tr.watched ? t("search.watching") : t("search.watch")}
          </Button>
        </Card>
      ))}
    </section>
  );
}
