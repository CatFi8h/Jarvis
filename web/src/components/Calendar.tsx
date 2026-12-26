// Calendar: a month grid limited to [min, max] (YYYY-MM-DD, Tbilisi dates).
import { ChevronLeft, ChevronRight } from "lucide-react";
import { useState } from "react";
import { cn } from "@/lib/utils";

function monthStart(d: string): string {
  return `${d.slice(0, 7)}-01`;
}
function addMonths(m: string, n: number): string {
  const d = new Date(`${m}T00:00:00Z`);
  d.setUTCMonth(d.getUTCMonth() + n);
  return d.toISOString().slice(0, 10);
}

export function Calendar({
  value,
  min,
  max,
  lang,
  onSelect,
}: {
  value?: string;
  min: string;
  max: string;
  lang: string;
  onSelect: (d: string) => void;
}) {
  const [month, setMonth] = useState(monthStart(value ?? min));
  const first = new Date(`${month}T00:00:00Z`);
  const offset = (first.getUTCDay() + 6) % 7; // Monday-first
  const days = new Date(Date.UTC(first.getUTCFullYear(), first.getUTCMonth() + 1, 0)).getUTCDate();
  const title = new Intl.DateTimeFormat(lang, { month: "long", year: "numeric", timeZone: "UTC" }).format(
    first,
  );
  const weekdays = Array.from({ length: 7 }, (_, i) =>
    new Intl.DateTimeFormat(lang, { weekday: "narrow", timeZone: "UTC" }).format(
      new Date(Date.UTC(2024, 0, 1 + i)),
    ),
  );
  const cells: (string | null)[] = [
    ...Array.from({ length: offset }, () => null),
    ...Array.from({ length: days }, (_, i) => `${month.slice(0, 8)}${String(i + 1).padStart(2, "0")}`),
  ];
  const canPrev = monthStart(min) < month;
  const canNext = addMonths(month, 1) <= max;

  return (
    <div className="w-72 select-none p-3">
      <div className="mb-2 flex items-center justify-between">
        <button
          type="button"
          aria-label="previous month"
          disabled={!canPrev}
          onClick={() => setMonth(addMonths(month, -1))}
          className="rounded-md p-1 disabled:opacity-30"
        >
          <ChevronLeft className="h-4 w-4" />
        </button>
        <span className="text-sm font-medium capitalize">{title}</span>
        <button
          type="button"
          aria-label="next month"
          disabled={!canNext}
          onClick={() => setMonth(addMonths(month, 1))}
          className="rounded-md p-1 disabled:opacity-30"
        >
          <ChevronRight className="h-4 w-4" />
        </button>
      </div>
      <div className="grid grid-cols-7 gap-1 text-center text-xs">
        {weekdays.map((w, i) => (
          <span key={i} className="py-1 text-muted-foreground">
            {w}
          </span>
        ))}
        {cells.map((d, i) =>
          d === null ? (
            <span key={`e${i}`} />
          ) : (
            <button
              key={d}
              type="button"
              disabled={d < min || d > max}
              onClick={() => onSelect(d)}
              aria-pressed={d === value}
              className={cn(
                "rounded-md py-1.5 transition-colors duration-150 disabled:opacity-25",
                d === value ? "bg-primary text-primary-foreground" : "hover:bg-accent",
              )}
            >
              {Number(d.slice(8))}
            </button>
          ),
        )}
      </div>
    </div>
  );
}
