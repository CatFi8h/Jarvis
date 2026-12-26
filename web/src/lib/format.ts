// Dates are shown in Asia/Tbilisi: GR business dates and departure times are
// Tbilisi-local regardless of where the user is.
export const TZ = "Asia/Tbilisi";

/** formatDate renders a YYYY-MM-DD business date, e.g. "Fri, 15 Jan". */
export function formatDate(isoDate: string, lang: string): string {
  const d = new Date(`${isoDate}T12:00:00+04:00`);
  return new Intl.DateTimeFormat(lang, {
    weekday: "short",
    day: "numeric",
    month: "short",
    timeZone: TZ,
  }).format(d);
}

/** formatDateTime renders an RFC 3339 timestamp in Tbilisi time. */
export function formatDateTime(iso: string, lang: string): string {
  return new Intl.DateTimeFormat(lang, {
    day: "numeric",
    month: "short",
    hour: "2-digit",
    minute: "2-digit",
    timeZone: TZ,
  }).format(new Date(iso));
}

/** tbilisiToday is today's date in Tbilisi as YYYY-MM-DD. */
export function tbilisiToday(now = new Date()): string {
  return new Intl.DateTimeFormat("en-CA", { timeZone: TZ }).format(now);
}

/** addDays shifts a YYYY-MM-DD date. */
export function addDays(isoDate: string, days: number): string {
  const d = new Date(`${isoDate}T00:00:00Z`);
  d.setUTCDate(d.getUTCDate() + days);
  return d.toISOString().slice(0, 10);
}

/** durationMin is minutes between two HH:MM times (overnight-safe), null if unknown. */
export function durationMin(dep?: string, arr?: string): number | null {
  if (!dep || !arr) return null;
  const toMin = (t: string) => {
    const [h, m] = t.split(":").map(Number);
    return (h ?? 0) * 60 + (m ?? 0);
  };
  let d = toMin(arr) - toMin(dep);
  if (d < 0) d += 24 * 60;
  return d;
}

/** formatDuration renders minutes as "5h 20m" in lang (Intl.DurationFormat when available). */
export function formatDuration(min: number, lang: string): string {
  const h = Math.floor(min / 60);
  const m = min % 60;
  const DF = (
    Intl as unknown as { DurationFormat?: new (l: string, o: object) => { format: (d: object) => string } }
  ).DurationFormat;
  if (DF) return new DF(lang, { style: "narrow" }).format({ hours: h, minutes: m });
  return `${h}h ${String(m).padStart(2, "0")}m`;
}

/** relativeTime renders "5 min ago" for an RFC 3339 time. */
export function relativeTime(iso: string, lang: string, now = Date.now()): string {
  const sec = Math.round((new Date(iso).getTime() - now) / 1000);
  const rtf = new Intl.RelativeTimeFormat(lang, { numeric: "auto", style: "short" });
  const abs = Math.abs(sec);
  if (abs < 60) return rtf.format(sec, "second");
  if (abs < 3600) return rtf.format(Math.round(sec / 60), "minute");
  if (abs < 86400) return rtf.format(Math.round(sec / 3600), "hour");
  return rtf.format(Math.round(sec / 86400), "day");
}
