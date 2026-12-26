// The ECharts renderer (loaded lazily by Chart). Only the chart types and
// components we use are registered, which keeps the chunk small.
import { useEffect, useRef, useState } from "react";
import { BarChart, HeatmapChart, LineChart } from "echarts/charts";
import {
  DataZoomComponent,
  GridComponent,
  LegendComponent,
  MarkLineComponent,
  TooltipComponent,
  VisualMapComponent,
} from "echarts/components";
import * as echarts from "echarts/core";
import { SVGRenderer } from "echarts/renderers";
import { chartColors, type ChartColors } from "./chartTheme";

echarts.use([
  LineChart,
  BarChart,
  HeatmapChart,
  GridComponent,
  TooltipComponent,
  LegendComponent,
  VisualMapComponent,
  DataZoomComponent,
  MarkLineComponent,
  SVGRenderer,
]);

export interface EChartProps {
  /** Builds the option from theme colours (called again on theme change). */
  option: (c: ChartColors) => echarts.EChartsCoreOption;
  /** Accessible name of the chart. */
  ariaLabel: string;
  /** Text summary for screen readers (what the chart shows). */
  summary: string;
  height?: number;
  className?: string;
  onClick?: (params: { data?: unknown; value?: unknown }) => void;
}

/** useThemeVersion bumps when <html> class (dark/tg) or inline theme vars change. */
function useThemeVersion(): number {
  const [v, setV] = useState(0);
  useEffect(() => {
    const mo = new MutationObserver(() => setV((x) => x + 1));
    mo.observe(document.documentElement, { attributes: true, attributeFilter: ["class", "style"] });
    return () => mo.disconnect();
  }, []);
  return v;
}

export default function EChart({ option, ariaLabel, height = 240, className, onClick }: EChartProps) {
  const el = useRef<HTMLDivElement>(null);
  const chart = useRef<echarts.ECharts | null>(null);
  const themeVersion = useThemeVersion();

  useEffect(() => {
    if (!el.current) return;
    const c = echarts.init(el.current, undefined, { renderer: "svg" });
    chart.current = c;
    const ro = new ResizeObserver(() => c.resize());
    ro.observe(el.current);
    return () => {
      ro.disconnect();
      c.dispose();
      chart.current = null;
    };
  }, []);

  useEffect(() => {
    const c = chart.current;
    if (!c) return;
    c.off("click");
    if (onClick) c.on("click", (p) => onClick(p));
  }, [onClick]);

  useEffect(() => {
    chart.current?.setOption({ backgroundColor: "transparent", ...option(chartColors()) }, true);
  }, [option, themeVersion]);

  return <div ref={el} role="img" aria-label={ariaLabel} className={className} style={{ height }} />;
}
