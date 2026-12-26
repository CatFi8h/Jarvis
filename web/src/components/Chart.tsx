// Chart is the typed, accessible ECharts wrapper. ECharts is big, so the
// renderer lives in its own chunk and loads on first use. Options are built
// from the current theme colours and rebuilt when light/dark changes.
import { lazy, Suspense } from "react";
import { Skeleton } from "@/components/ui/skeleton";
import type { EChartProps } from "./EChart";

const EChart = lazy(() => import("./EChart"));

export type { EChartProps };

export function Chart(props: EChartProps) {
  return (
    <figure className="relative">
      <Suspense fallback={<Skeleton style={{ height: props.height ?? 240 }} />}>
        <EChart {...props} />
      </Suspense>
      <figcaption className="sr-only-summary">{props.summary}</figcaption>
    </figure>
  );
}
