// Chart is the typed ECharts wrapper. ECharts is big, so the implementation
// lives in its own chunk and loads on first use (keeps the initial bundle small).
import { lazy, Suspense } from "react";
import type { EChartProps } from "./EChart";

const EChart = lazy(() => import("./EChart"));

export type { EChartProps };

export function Chart(props: EChartProps) {
  return (
    <Suspense
      fallback={<div style={{ height: props.height ?? 240 }} className="animate-pulse rounded-lg bg-muted" />}
    >
      <EChart {...props} />
    </Suspense>
  );
}
