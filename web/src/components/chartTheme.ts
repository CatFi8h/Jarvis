// Chart colours come from the CSS design tokens, so charts follow light/dark
// and the Telegram theme like the rest of the UI.
export interface ChartColors {
  text: string;
  muted: string;
  border: string;
  primary: string;
  ok: string;
  warn: string;
  bad: string;
  background: string;
  series: string[];
}

function cssVar(name: string, fallback: string): string {
  if (typeof window === "undefined") return fallback;
  const v = getComputedStyle(document.documentElement).getPropertyValue(name).trim();
  return v || fallback;
}

export function chartColors(): ChartColors {
  const primary = cssVar("--primary", "#3b82f6");
  return {
    text: cssVar("--foreground", "#111"),
    muted: cssVar("--muted-foreground", "#777"),
    border: cssVar("--border", "#ddd"),
    primary,
    ok: cssVar("--success", "#16a34a"),
    warn: cssVar("--warning", "#f59e0b"),
    bad: cssVar("--destructive", "#dc2626"),
    background: cssVar("--background", "#fff"),
    // Second colour is teal, not violet: Telegram's dark accent is already violet.
    series: [primary, "#14b8a6", "#f97316", "#ec4899", "#8b5cf6", "#64748b"],
  };
}
