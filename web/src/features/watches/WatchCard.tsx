import { Bell, BellOff, ExternalLink, Pause, Play, RefreshCw, Trash2 } from "lucide-react";
import { useState } from "react";
import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import { ApiError, type Schemas } from "@/api/client";
import { useCheckWatch, useDeleteWatch, useHistory, usePatchWatch } from "@/api/queries";
import { Sparkline } from "@/components/Sparkline";
import { Button } from "@/components/ui/button";
import { Card } from "@/components/ui/card";
import { ConfirmDialog } from "@/components/ui/dialog";
import { Pill, type Tone } from "@/components/ui/pill";
import { formatDate, relativeTime } from "@/lib/format";
import { haptic, openExternal } from "@/lib/platform";

type Watch = Schemas["Watch"];

/** watchStatus → pill tone + i18n key. */
export function statusOf(w: Watch): { tone: Tone; key: string } {
  if (w.status === "expired") return { tone: "muted", key: "watches.status.expired" };
  if (w.status === "cancelled") return { tone: "muted", key: "watches.status.cancelled" };
  if (w.status === "paused") return { tone: "warn", key: "watches.status.paused" };
  if (w.available) return { tone: "ok", key: "watches.status.available" };
  return { tone: "info", key: "watches.status.watching" };
}

/** totals turns history series into total free seats over time (for the sparkline). */
export function totals(series: Schemas["History"]["series"]): number[] {
  const events = series.flatMap((s) => s.points.map((p) => ({ t: p.t, cls: s.class, free: p.free })));
  events.sort((a, b) => a.t.localeCompare(b.t));
  const cur = new Map<string, number>();
  return events.map((e) => {
    cur.set(e.cls, e.free);
    return [...cur.values()].reduce((a, b) => a + b, 0);
  });
}

export function WatchCard({ w, detail = false }: { w: Watch; detail?: boolean }) {
  const { t, i18n } = useTranslation();
  const check = useCheckWatch();
  const patch = usePatchWatch();
  const del = useDeleteWatch();
  const history = useHistory(w.id, !detail && w.status === "active");
  const [confirm, setConfirm] = useState(false);
  const st = statusOf(w);
  const live = w.status === "active" || w.status === "paused";
  const err = check.error ?? patch.error ?? del.error;

  const title = w.route ?? w.label;
  const spark = history.data ? totals(history.data.series) : [];

  return (
    <Card className="space-y-3" data-testid={`watch-${w.id}`}>
      <div className="flex items-start justify-between gap-2">
        <Link to={`/watches/${w.id}`} className="min-w-0">
          <p className="truncate font-semibold">{title}</p>
          <p className="text-sm text-muted-foreground">
            {w.target}
            {w.date && !detail ? ` · ${formatDate(w.date, i18n.language)}` : ""}
          </p>
        </Link>
        <div className="flex shrink-0 flex-col items-end gap-1">
          <Pill tone={st.tone}>{t(st.key)}</Pill>
          {w.muted && (
            <Pill tone="muted">
              <BellOff className="h-3 w-3" aria-hidden /> {t("watches.muted")}
            </Pill>
          )}
        </div>
      </div>

      <div className="flex items-center justify-between gap-3">
        <p className={w.available ? "text-sm text-success" : "text-sm text-muted-foreground"}>
          {w.last_result}
        </p>
        {spark.length > 1 && (
          <Sparkline values={spark} label={t("watches.sparkline")} className="shrink-0 text-primary" />
        )}
      </div>
      {w.last_checked_at && (
        <p className="text-xs text-muted-foreground">
          {t("watches.checked", { when: relativeTime(w.last_checked_at, i18n.language) })}
        </p>
      )}

      {live && (
        <div className="flex flex-wrap gap-2">
          {w.available && w.book_url && (
            <Button size="sm" onClick={() => openExternal(w.book_url ?? "")}>
              <ExternalLink className="h-4 w-4" aria-hidden />{" "}
              {w.target ? t("watches.bookTrain", { train: w.target }) : t("watches.book")}
            </Button>
          )}
          <Button
            size="sm"
            variant="secondary"
            disabled={check.isPending || w.status !== "active"}
            onClick={() => check.mutate(w.id, { onSuccess: () => haptic.tap() })}
          >
            <RefreshCw className={check.isPending ? "h-4 w-4 animate-spin" : "h-4 w-4"} aria-hidden />{" "}
            {t("watches.check")}
          </Button>
          <Button
            size="sm"
            variant="outline"
            aria-label={w.status === "paused" ? t("watches.resume") : t("watches.pause")}
            onClick={() => patch.mutate({ id: w.id, patch: { paused: w.status !== "paused" } })}
          >
            {w.status === "paused" ? <Play className="h-4 w-4" /> : <Pause className="h-4 w-4" />}
          </Button>
          <Button
            size="sm"
            variant="outline"
            aria-label={w.muted ? t("watches.unmute") : t("watches.mute")}
            onClick={() => patch.mutate({ id: w.id, patch: { muted: !w.muted } })}
          >
            {w.muted ? <Bell className="h-4 w-4" /> : <BellOff className="h-4 w-4" />}
          </Button>
          <Button size="sm" variant="outline" aria-label={t("watches.stop")} onClick={() => setConfirm(true)}>
            <Trash2 className="h-4 w-4 text-destructive" />
          </Button>
        </div>
      )}
      {err && (
        <p role="alert" className="text-sm text-destructive">
          {err instanceof ApiError ? err.message : String(err)}
        </p>
      )}
      <ConfirmDialog
        open={confirm}
        danger
        text={t("watches.confirmStop", {
          target: w.target ?? w.label,
          date: w.date ? formatDate(w.date, i18n.language) : "",
        })}
        confirm={t("watches.stop")}
        cancel={t("common.cancel")}
        onClose={() => setConfirm(false)}
        onConfirm={() => del.mutate(w.id, { onSuccess: () => haptic.success() })}
      />
    </Card>
  );
}
