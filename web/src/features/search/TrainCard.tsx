import { ExternalLink, Eye, Plus } from "lucide-react";
import { useTranslation } from "react-i18next";
import type { Schemas } from "@/api/client";
import { Button } from "@/components/ui/button";
import { Card } from "@/components/ui/card";
import { Pill, seatTone } from "@/components/ui/pill";
import { durationMin, formatDuration } from "@/lib/format";

type Train = Schemas["Train"];

export interface TrainCardProps {
  train: Train;
  bookUrl?: string;
  busy?: boolean;
  error?: string;
  onWatch: () => void;
  onBook: (url: string) => void;
}

/** TrainCard: number, departure → arrival, duration, seat classes, badges, actions. */
export function TrainCard({ train: t, bookUrl, busy, error, onWatch, onBook }: TrainCardProps) {
  const { t: tr, i18n } = useTranslation();
  const dur = durationMin(t.dep_time, t.arr_time);
  const lowest = t.classes.filter((c) => c.seats > 0).sort((a, b) => a.price - b.price)[0];
  const hasSeats = t.seats_known && t.total_seats > 0;

  return (
    <Card className="space-y-3" data-testid={`train-${t.number}`}>
      <div className="flex items-start justify-between gap-3">
        <div className="min-w-0">
          <div className="flex flex-wrap items-baseline gap-x-2">
            <span className="text-lg font-semibold tabular-nums">
              {t.dep_time}
              {t.arr_time ? ` → ${t.arr_time}` : ""}
            </span>
            {dur !== null && (
              <span className="text-xs text-muted-foreground">{formatDuration(dur, i18n.language)}</span>
            )}
          </div>
          <p className="text-sm text-muted-foreground">
            N{t.number}
            {t.origin ? ` · ${tr("search.from", { origin: t.origin })}` : ""}
          </p>
        </div>
        <div className="flex shrink-0 flex-col items-end gap-1">
          {t.watched && (
            <Pill tone="info">
              <Eye className="h-3 w-3" aria-hidden /> {tr("search.watched")}
            </Pill>
          )}
          {!t.seats_known ? (
            <Pill tone="muted">{tr("search.onSaleSoon")}</Pill>
          ) : (
            <Pill tone={seatTone(t.total_seats)}>
              {t.total_seats > 0 ? tr("search.seats", { count: t.total_seats }) : tr("search.soldOut")}
            </Pill>
          )}
        </div>
      </div>

      {t.seats_known && t.classes.length > 0 && (
        <ul className="flex flex-wrap gap-1.5" aria-label={tr("search.classes")}>
          {t.classes.map((c) => (
            <li key={c.name}>
              <Pill tone={seatTone(c.seats)}>
                {c.name}: {c.seats}
              </Pill>
            </li>
          ))}
        </ul>
      )}
      {lowest && (
        <p className="text-sm">
          {tr("search.fromPrice", { price: lowest.price, currency: lowest.currency })}
        </p>
      )}

      <div className="flex flex-wrap gap-2">
        {hasSeats && bookUrl && (
          <Button size="sm" onClick={() => onBook(bookUrl)}>
            {/* gr.com.ge opens the day's list; the label says which train to pick there. */}
            <ExternalLink className="h-4 w-4" aria-hidden />{" "}
            {tr("search.bookTrain", { train: `N${String(t.number)} ${t.dep_time}` })}
          </Button>
        )}
        {t.watched ? (
          <Button size="sm" variant="secondary" disabled>
            {tr("search.watching")}
          </Button>
        ) : (
          <Button size="sm" variant={hasSeats ? "outline" : "default"} disabled={busy} onClick={onWatch}>
            <Plus className="h-4 w-4" aria-hidden /> {tr("search.watch")}
          </Button>
        )}
      </div>
      {error && (
        <p role="alert" className="text-sm text-destructive">
          {error}
        </p>
      )}
    </Card>
  );
}
