// Dashboard: KPI tiles (week over week), provider health, and three charts.
import { AlertTriangle } from "lucide-react";
import { useCallback, useMemo } from "react";
import { useTranslation } from "react-i18next";
import type { Schemas } from "@/api/client";
import { Chart } from "@/components/Chart";
import type { ChartColors } from "@/components/chartTheme";
import { ErrorBox } from "@/components/Feedback";
import { Card } from "@/components/ui/card";
import { Pill } from "@/components/ui/pill";
import { CardSkeletons } from "@/components/ui/skeleton";
import { formatDate, formatDateTime, relativeTime } from "@/lib/format";
import { useStats } from "./api";
import { KpiTile, PageTitle } from "./ui";

type Stats = Schemas["Stats"];

const kpiKeys = ["users", "new_7d", "dau", "active_watches", "alerts_today"] as const;

export function DashboardPage() {
  const { t, i18n } = useTranslation();
  const st = useStats();
  if (st.isPending) return <CardSkeletons count={3} />;
  if (st.isError) return <ErrorBox error={st.error} onRetry={() => void st.refetch()} />;
  const s = st.data;
  const open = s.providers.filter((p) => p.breaker !== "closed");
  return (
    <div className="space-y-5">
      <PageTitle>{t("admin.nav.dashboard")}</PageTitle>
      {open.length > 0 && (
        <div
          role="alert"
          className="flex items-start gap-2 rounded-lg bg-destructive px-4 py-3 text-sm text-white"
        >
          <AlertTriangle className="mt-0.5 h-4 w-4 shrink-0" aria-hidden />
          {t("admin.breakerOpen", { providers: open.map((p) => p.name).join(", ") })}
        </div>
      )}
      <section className="grid grid-cols-2 gap-3 md:grid-cols-5" aria-label={t("admin.kpis")}>
        {kpiKeys.map((k) => (
          <KpiTile
            key={k}
            label={t(`admin.kpi.${k}`)}
            value={s.kpis[k].value}
            prev={s.kpis[k].prev ?? null}
          />
        ))}
      </section>
      <section className="grid gap-3 md:grid-cols-2" aria-label={t("admin.providers")}>
        {s.providers.map((p) => (
          <ProviderCard key={p.name} p={p} />
        ))}
      </section>
      <div className="grid gap-3 lg:grid-cols-2">
        <Card className="space-y-2">
          <h2 className="font-medium">{t("admin.chart.alerts")}</h2>
          <AlertsChart s={s} />
        </Card>
        <Card className="space-y-2">
          <h2 className="font-medium">{t("admin.chart.polls")}</h2>
          <PollsChart s={s} />
        </Card>
        <Card className="space-y-2 lg:col-span-2">
          <h2 className="font-medium">{t("admin.chart.top")}</h2>
          <TopChart s={s} />
        </Card>
      </div>
      <p className="text-xs text-muted-foreground">
        {t("admin.app", {
          version: s.app.version,
          commit: s.app.commit ? s.app.commit.slice(0, 7) : "—",
          since: relativeTime(s.app.started_at, i18n.language),
        })}
      </p>
    </div>
  );
}

function ProviderCard({ p }: { p: Schemas["ProviderState"] }) {
  const { t, i18n } = useTranslation();
  const tone = p.breaker === "open" ? "bad" : p.breaker === "half-open" ? "warn" : "ok";
  return (
    <Card className="space-y-2" data-testid={`provider-${p.name}`}>
      <div className="flex items-center justify-between gap-2">
        <h2 className="font-semibold uppercase">{p.name}</h2>
        <Pill tone={tone}>{t(`admin.breaker.${p.breaker}`)}</Pill>
      </div>
      <dl className="grid grid-cols-2 gap-x-3 gap-y-1 text-sm">
        <dt className="text-muted-foreground">{t("admin.lastOk")}</dt>
        <dd>{p.last_ok ? relativeTime(p.last_ok, i18n.language) : "—"}</dd>
        <dt className="text-muted-foreground">{t("admin.errorRate")}</dt>
        <dd className={p.error_rate_1h > 0.2 ? "text-destructive" : undefined}>
          {(p.error_rate_1h * 100).toFixed(1)}% ({p.failed_1h}/{p.polls_1h})
        </dd>
        {p.open_until && (
          <>
            <dt className="text-muted-foreground">{t("admin.openUntil")}</dt>
            <dd>{formatDateTime(p.open_until, i18n.language)}</dd>
          </>
        )}
      </dl>
    </Card>
  );
}

function AlertsChart({ s }: { s: Stats }) {
  const { t, i18n } = useTranslation();
  const option = useCallback(
    (c: ChartColors) => ({
      grid: { left: 36, right: 8, top: 8, bottom: 28 },
      tooltip: { trigger: "axis" },
      xAxis: {
        type: "category",
        data: s.alerts_per_day.map((a) => formatDate(a.day, i18n.language)),
        axisLabel: { color: c.muted, hideOverlap: true },
        axisLine: { lineStyle: { color: c.border } },
      },
      yAxis: {
        type: "value",
        minInterval: 1,
        axisLabel: { color: c.muted },
        splitLine: { lineStyle: { color: c.border } },
      },
      series: [
        {
          type: "bar",
          name: t("admin.chart.alerts"),
          data: s.alerts_per_day.map((a) => a.count),
          itemStyle: { color: c.primary, borderRadius: [3, 3, 0, 0] },
        },
      ],
    }),
    [s, i18n.language, t],
  );
  const total = s.alerts_per_day.reduce((n, a) => n + a.count, 0);
  return (
    <Chart
      option={option}
      ariaLabel={t("admin.chart.alerts")}
      summary={t("admin.chart.alertsSummary", { total, days: s.alerts_per_day.length })}
      height={220}
    />
  );
}

function PollsChart({ s }: { s: Stats }) {
  const { t } = useTranslation();
  const providers = useMemo(() => [...new Set(s.polls_per_hour.map((p) => p.provider))], [s]);
  const option = useCallback(
    (c: ChartColors) => ({
      color: c.series,
      grid: { left: 40, right: 48, top: 32, bottom: 28 },
      legend: { top: 0, textStyle: { color: c.text } },
      tooltip: { trigger: "axis" },
      xAxis: {
        type: "time",
        axisLabel: { color: c.muted, hideOverlap: true },
        axisLine: { lineStyle: { color: c.border } },
      },
      yAxis: [
        {
          type: "value",
          min: 0,
          max: 100,
          name: "%",
          axisLabel: { color: c.muted },
          splitLine: { lineStyle: { color: c.border } },
        },
        { type: "value", name: "p95 ms", axisLabel: { color: c.muted }, splitLine: { show: false } },
      ],
      series: providers.flatMap((name) => {
        const rows = s.polls_per_hour.filter((p) => p.provider === name);
        return [
          {
            type: "line",
            name: `${name} ${t("admin.chart.success")}`,
            showSymbol: false,
            data: rows.map((p) => [p.hour, Math.round(p.success_rate * 1000) / 10]),
          },
          {
            type: "line",
            name: `${name} p95`,
            yAxisIndex: 1,
            showSymbol: false,
            lineStyle: { type: "dashed" },
            data: rows.map((p) => [p.hour, Math.round(p.p95_ms)]),
          },
        ];
      }),
    }),
    [s, providers, t],
  );
  const total = s.polls_per_hour.reduce((n, p) => n + p.total, 0);
  const ok = s.polls_per_hour.reduce((n, p) => n + p.ok, 0);
  return (
    <Chart
      option={option}
      ariaLabel={t("admin.chart.polls")}
      summary={t("admin.chart.pollsSummary", { total, rate: total ? ((ok / total) * 100).toFixed(1) : "—" })}
      height={240}
    />
  );
}

function TopChart({ s }: { s: Stats }) {
  const { t, i18n } = useTranslation();
  const rows = useMemo(() => [...s.top_targets].reverse(), [s]); // largest on top
  const label = useCallback(
    (x: Stats["top_targets"][number]) =>
      x.date ? `${x.label} · ${formatDate(x.date, i18n.language)}` : x.label,
    [i18n.language],
  );
  const option = useCallback(
    (c: ChartColors) => ({
      grid: { left: 8, right: 24, top: 8, bottom: 8, containLabel: true },
      tooltip: { trigger: "axis", axisPointer: { type: "shadow" } },
      xAxis: {
        type: "value",
        minInterval: 1,
        axisLabel: { color: c.muted },
        splitLine: { lineStyle: { color: c.border } },
      },
      yAxis: {
        type: "category",
        data: rows.map(label),
        axisLabel: { color: c.text },
        axisLine: { lineStyle: { color: c.border } },
      },
      series: [
        {
          type: "bar",
          data: rows.map((x) => x.count),
          itemStyle: { color: c.series[1], borderRadius: [0, 3, 3, 0] },
          label: { show: true, position: "right", color: c.muted },
        },
      ],
    }),
    [rows, label],
  );
  if (rows.length === 0) return <p className="text-sm text-muted-foreground">{t("admin.chart.topEmpty")}</p>;
  return (
    <Chart
      option={option}
      ariaLabel={t("admin.chart.top")}
      summary={s.top_targets.map((x) => `${label(x)}: ${String(x.count)}`).join("; ")}
      height={Math.max(160, rows.length * 30 + 20)}
    />
  );
}
