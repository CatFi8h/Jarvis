// Availability heatmap: date × train, coloured by the latest known free seats
// (only dates someone watches have data). Clicking a cell opens that day.
import { useCallback, useMemo } from "react";
import { useTranslation } from "react-i18next";
import { useAvailability } from "@/api/queries";
import { Chart } from "@/components/Chart";
import type { ChartColors } from "@/components/chartTheme";
import { Empty, ErrorBox } from "@/components/Feedback";
import { Skeleton } from "@/components/ui/skeleton";
import { addDays, formatDate, tbilisiToday } from "@/lib/format";

export function Explore({ dir, onPick }: { dir: "tb" | "bt"; onPick: (date: string) => void }) {
  const { t, i18n } = useTranslation();
  const from = tbilisiToday();
  const to = addDays(from, 19); // the dates on sale (meta.max_date)
  const av = useAvailability(dir, from, to);

  const data = av.data;
  const option = useCallback(
    (c: ChartColors) => {
      if (!data) return {};
      const cells: [number, number, number | "-"][] = [];
      data.trains.forEach((tr, y) => tr.free.forEach((v, x) => cells.push([x, y, v ?? "-"])));
      return {
        grid: { left: 70, right: 8, top: 8, bottom: 56 },
        tooltip: {
          formatter: (p: { value: [number, number, number | "-"] }) => {
            const [x, y, v] = p.value;
            const tr = data.trains[y];
            return `${formatDate(data.dates[x] ?? "", i18n.language)} · N${tr?.train_no ?? ""} ${tr?.dep_time ?? ""}<br/>${
              v === "-" ? t("explore.unknown") : t("search.seats", { count: v })
            }`;
          },
        },
        xAxis: {
          type: "category",
          data: data.dates.map((d) => formatDate(d, i18n.language)),
          axisLabel: { color: c.muted, rotate: 60, fontSize: 10 },
          axisLine: { lineStyle: { color: c.border } },
        },
        yAxis: {
          type: "category",
          data: data.trains.map((tr) => `${tr.dep_time} N${tr.train_no}`),
          axisLabel: { color: c.muted, fontSize: 11 },
          axisLine: { lineStyle: { color: c.border } },
        },
        visualMap: {
          type: "piecewise",
          show: false,
          pieces: [
            { value: 0, color: c.bad },
            { gte: 1, lt: 5, color: c.warn },
            { gte: 5, color: c.ok },
          ],
          outOfRange: { color: c.border },
        },
        series: [
          {
            type: "heatmap",
            data: cells,
            itemStyle: { borderColor: c.background, borderWidth: 2, borderRadius: 3 },
          },
        ],
      };
    },
    [data, i18n.language, t],
  );

  const onClick = useCallback(
    (p: { value?: unknown }) => {
      const x = (p.value as [number] | undefined)?.[0];
      const day = x === undefined ? undefined : data?.dates[x];
      if (day) onPick(day);
    },
    [data, onPick],
  );

  const summary = useMemo(() => {
    if (!data) return "";
    const known = data.trains.reduce((n, tr) => n + tr.free.filter((v) => v !== null && v > 0).length, 0);
    return t("explore.summary", { trains: data.trains.length, days: data.dates.length, available: known });
  }, [data, t]);

  if (av.isPending) return <Skeleton className="h-72" />;
  if (av.isError) return <ErrorBox error={av.error} onRetry={() => void av.refetch()} />;
  if (av.data.trains.length === 0) return <Empty>{t("explore.empty")}</Empty>;

  return (
    <div className="space-y-2">
      <p className="text-sm text-muted-foreground">{t("explore.hint")}</p>
      <div className="flex gap-3 text-xs text-muted-foreground" aria-hidden>
        <span>
          <span className="mr-1 inline-block h-2 w-2 rounded-full bg-success" />
          {t("explore.many")}
        </span>
        <span>
          <span className="mr-1 inline-block h-2 w-2 rounded-full bg-warning" />
          {t("explore.few")}
        </span>
        <span>
          <span className="mr-1 inline-block h-2 w-2 rounded-full bg-destructive" />
          {t("explore.none")}
        </span>
      </div>
      <Chart
        option={option}
        onClick={onClick}
        ariaLabel={t("explore.title")}
        summary={summary}
        height={Math.max(180, 40 + av.data.trains.length * 28 + 56)}
      />
    </div>
  );
}
