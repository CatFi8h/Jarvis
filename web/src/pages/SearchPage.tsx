// Search: direction (with swap) → date (14-day strip + calendar) → train
// cards with Watch / Book. The "Calendar" view is the availability heatmap.
// State lives in the URL (?dir=&date=&view=) so heatmap clicks and reloads land
// on the same search.
import { ArrowLeftRight, CalendarDays } from "lucide-react";
import { useState } from "react";
import { useTranslation } from "react-i18next";
import { useSearchParams } from "react-router";
import { ApiError } from "@/api/client";
import { useCreateWatch, useMeta, useTrains } from "@/api/queries";
import { Calendar } from "@/components/Calendar";
import { Empty, ErrorBox } from "@/components/Feedback";
import { Button } from "@/components/ui/button";
import { CardSkeletons, Skeleton } from "@/components/ui/skeleton";
import { useToast } from "@/components/ui/toast";
import { Explore } from "@/features/search/Explore";
import { TrainCard } from "@/features/search/TrainCard";
import { addDays, formatDate, tbilisiToday } from "@/lib/format";
import { haptic, openExternal } from "@/lib/platform";
import { cn } from "@/lib/utils";

type Dir = "tb" | "bt";

export function SearchPage() {
  const { t, i18n } = useTranslation();
  const meta = useMeta();
  const [params, setParams] = useSearchParams();
  const [calOpen, setCalOpen] = useState(false);

  const dir: Dir = params.get("dir") === "bt" ? "bt" : "tb";
  const view = params.get("view") === "calendar" ? "calendar" : "trains";
  const today = tbilisiToday();
  const date = params.get("date") ?? today;
  const set = (patch: Record<string, string>) =>
    setParams((p) => {
      const next = new URLSearchParams(p);
      for (const [k, v] of Object.entries(patch)) next.set(k, v);
      return next;
    });

  if (meta.isPending) return <Skeleton className="h-40" />;
  if (meta.isError) return <ErrorBox error={meta.error} onRetry={() => void meta.refetch()} />;

  const d = meta.data.directions.find((x) => x.token === dir) ?? meta.data.directions[0];
  const min = meta.data.min_date || today;
  const max = meta.data.max_date || addDays(today, 19); // gr.com.ge sells 20 days ahead
  const strip = Array.from({ length: 14 }, (_, i) => addDays(today, i)).filter((x) => x <= max);

  return (
    <div className="space-y-5">
      <div className="flex items-center gap-2">
        <div className="flex min-w-0 flex-1 items-center justify-between rounded-lg bg-card px-4 py-3">
          <span className="truncate font-semibold">{d?.from}</span>
          <Button
            variant="ghost"
            size="icon"
            aria-label={t("search.swap")}
            onClick={() => {
              haptic.tap();
              set({ dir: dir === "tb" ? "bt" : "tb" });
            }}
          >
            <ArrowLeftRight className="h-5 w-5" />
          </Button>
          <span className="truncate font-semibold">{d?.to}</span>
        </div>
      </div>

      <div className="inline-flex rounded-lg bg-muted p-1 text-sm" role="tablist">
        {(["trains", "calendar"] as const).map((v) => (
          <button
            key={v}
            role="tab"
            aria-selected={view === v}
            onClick={() => set({ view: v })}
            className={cn(
              "rounded-md px-3 py-1.5 transition-colors duration-150",
              view === v ? "bg-background font-medium shadow-sm" : "text-muted-foreground",
            )}
          >
            {t(v === "trains" ? "search.viewTrains" : "search.viewCalendar")}
          </button>
        ))}
      </div>

      {view === "calendar" ? (
        <Explore dir={dir} onPick={(day) => set({ date: day, view: "trains" })} />
      ) : (
        <>
          <div className="relative flex items-center gap-2">
            <div className="flex flex-1 gap-2 overflow-x-auto pb-1 [scrollbar-width:none]">
              {strip.map((day, i) => (
                <Button
                  key={day}
                  size="sm"
                  variant={date === day ? "default" : "outline"}
                  onClick={() => set({ date: day })}
                  className="shrink-0"
                >
                  {i === 0
                    ? t("search.today")
                    : i === 1
                      ? t("search.tomorrow")
                      : formatDate(day, i18n.language)}
                </Button>
              ))}
            </div>
            <Button
              size="icon"
              variant="secondary"
              aria-label={t("search.pickDate")}
              aria-expanded={calOpen}
              onClick={() => setCalOpen((o) => !o)}
            >
              <CalendarDays className="h-5 w-5" />
            </Button>
            {calOpen && (
              <div className="absolute right-0 top-12 z-20 rounded-lg border border-border bg-background shadow-xl">
                <Calendar
                  value={date}
                  min={min}
                  max={max}
                  lang={i18n.language}
                  onSelect={(day) => {
                    set({ date: day });
                    setCalOpen(false);
                  }}
                />
              </div>
            )}
          </div>
          <TrainList dir={dir} date={date} />
        </>
      )}
    </div>
  );
}

function TrainList({ dir, date }: { dir: Dir; date: string }) {
  const { t, i18n } = useTranslation();
  const trains = useTrains(dir, date);
  const create = useCreateWatch();
  const toast = useToast();
  const [busy, setBusy] = useState<number>();
  const [errors, setErrors] = useState<Record<number, string>>({});

  if (trains.isPending) return <CardSkeletons count={4} />;
  if (trains.isError) return <ErrorBox error={trains.error} onRetry={() => void trains.refetch()} />;

  const list = trains.data.trains;
  return (
    <section className="space-y-3" aria-label={t("search.trains", { date: formatDate(date, i18n.language) })}>
      <h2 className="text-sm font-medium text-muted-foreground">
        {t("search.trains", { date: formatDate(date, i18n.language) })}
      </h2>
      {list.length === 0 && <Empty>{t("search.noTrains")}</Empty>}
      {list.map((train) => (
        <TrainCard
          key={train.number}
          train={train}
          bookUrl={trains.data.book_url}
          busy={busy === train.number}
          error={errors[train.number]}
          onBook={openExternal}
          onWatch={() => {
            setBusy(train.number);
            create.mutate(
              {
                provider: "gr",
                params: { dir, date, train_number: String(train.number), dep_time: train.dep_time },
              },
              {
                onSuccess: (w) => {
                  haptic.success();
                  setErrors((e) => ({ ...e, [train.number]: "" }));
                  toast(w.available ? t("search.startedAvailable") : t("search.started"), "success");
                },
                onError: (e) => {
                  haptic.error();
                  // Server errors (quota_exceeded, validation…) show inline on the card.
                  setErrors((x) => ({ ...x, [train.number]: e instanceof ApiError ? e.message : String(e) }));
                },
                onSettled: () => setBusy(undefined),
              },
            );
          }}
        />
      ))}
    </section>
  );
}
