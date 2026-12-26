// Step-line timeline of free seats per class, with zoom/brush, tooltip and
// markers for alerts sent.
import { useCallback, useMemo } from "react";
import { useTranslation } from "react-i18next";
import type { Schemas } from "@/api/client";
import { Chart } from "@/components/Chart";
import type { ChartColors } from "@/components/chartTheme";
import { formatDateTime } from "@/lib/format";

export function HistoryChart({ history }: { history: Schemas["History"] }) {
  const { t, i18n } = useTranslation();
  const option = useCallback(
    (c: ChartColors) => ({
      color: c.series,
      grid: { left: 36, right: 12, top: 32, bottom: 64 },
      legend: { top: 0, textStyle: { color: c.text } },
      tooltip: { trigger: "axis" },
      xAxis: {
        type: "time",
        min: history.from,
        max: history.to,
        axisLabel: { color: c.muted, hideOverlap: true },
        axisLine: { lineStyle: { color: c.border } },
      },
      yAxis: {
        type: "value",
        minInterval: 1,
        axisLabel: { color: c.muted },
        splitLine: { lineStyle: { color: c.border } },
      },
      dataZoom: [
        { type: "inside" },
        { type: "slider", height: 20, bottom: 8, borderColor: c.border, textStyle: { color: c.muted } },
      ],
      series: history.series.map((s, i) => ({
        name: s.class,
        type: "line",
        step: "end",
        showSymbol: false,
        // Extend each series to "now" so the last value is visible.
        data: [
          ...s.points.map((p) => [p.t, p.free]),
          ...(s.points.length ? [[history.to, s.points.at(-1)?.free]] : []),
        ],
        markLine:
          i === 0 && history.alerts.length
            ? {
                symbol: "none",
                silent: true,
                label: { formatter: "🔔", position: "end" },
                lineStyle: { color: c.ok, type: "dashed" },
                data: history.alerts.map((a) => ({ xAxis: a })),
              }
            : undefined,
      })),
    }),
    [history],
  );

  const summary = useMemo(() => {
    const parts = history.series.map((s) => `${s.class}: ${s.points.at(-1)?.free ?? 0}`);
    return t("detail.summary", {
      classes: parts.join(", ") || "—",
      alerts: history.alerts.length,
      from: formatDateTime(history.from, i18n.language),
    });
  }, [history, t, i18n.language]);

  return <Chart option={option} ariaLabel={t("detail.chartTitle")} summary={summary} height={280} />;
}
