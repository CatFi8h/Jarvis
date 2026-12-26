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
