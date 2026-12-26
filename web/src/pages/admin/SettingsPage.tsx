// Settings: a typed form over the editable app_settings keys. The server
// validates again; changes apply within the 30 s settings cache, no restart.
import { useState } from "react";
import { useTranslation } from "react-i18next";
import type { TFunction } from "i18next";
import { ApiError, type Schemas } from "@/api/client";
import { ErrorBox } from "@/components/Feedback";
import { Button } from "@/components/ui/button";
import { Card } from "@/components/ui/card";
import { Skeleton } from "@/components/ui/skeleton";
import { useToast } from "@/components/ui/toast";
import { relativeTime } from "@/lib/format";
import { useAdminSettings, usePutSettings } from "./api";
import { Input, PageTitle } from "./ui";

type Setting = Schemas["Setting"];

const durRe = /^(\d+(\.\d+)?(ns|us|µs|ms|s|m|h))+$/;

/** parseDuration converts a Go-style duration ("1h30m") to ms, null if invalid. */
export function parseDuration(s: string): number | null {
  if (!durRe.test(s)) return null;
  const unit: Record<string, number> = { ns: 1e-6, us: 1e-3, µs: 1e-3, ms: 1, s: 1e3, m: 6e4, h: 36e5 };
  let ms = 0;
  for (const m of s.matchAll(/(\d+(?:\.\d+)?)(ns|us|µs|ms|s|m|h)/g))
    ms += Number(m[1]) * (unit[m[2] ?? "ms"] ?? 0);
  return ms;
}

/** validate mirrors the server rules for instant feedback; "" = valid. */
export function validate(def: Setting, raw: string, t: TFunction): string {
  if (def.type === "duration") {
    const ms = parseDuration(raw.trim());
    if (ms === null) return t("admin.settings.badDuration");
    if (def.zero_off && ms === 0) return "";
    const min = parseDuration(String(def.min));
    if (min !== null && ms < min)
      return t(def.zero_off ? "admin.settings.minOrOff" : "admin.settings.min", { min: String(def.min) });
    return "";
  }
  const n = Number(raw);
  if (raw.trim() === "" || Number.isNaN(n)) return t("admin.settings.badNumber");
  if (def.type === "integer" && !Number.isInteger(n)) return t("admin.settings.badInteger");
  if (n < Number(def.min) || n > Number(def.max))
    return t("admin.settings.range", { min: String(def.min), max: String(def.max) });
  return "";
}

const show = (v: unknown): string =>
  v === null || v === undefined ? "" : typeof v === "string" ? v : JSON.stringify(v);

export function AdminSettingsPage() {
  const { t, i18n } = useTranslation();
  const settings = useAdminSettings();
  const put = usePutSettings();
  const toast = useToast();
  const [draft, setDraft] = useState<Record<string, string>>({});

  if (settings.isPending) return <Skeleton className="h-96" />;
  if (settings.isError) return <ErrorBox error={settings.error} onRetry={() => void settings.refetch()} />;

  const items = settings.data.items;
  const changed = Object.entries(draft).filter(([k, v]) => show(items.find((i) => i.key === k)?.value) !== v);
  const errs = Object.fromEntries(
    changed.map(([k, v]) => {
      const def = items.find((i) => i.key === k);
      return [k, def ? validate(def, v, t) : ""];
    }),
  );
  const invalid = Object.values(errs).some(Boolean);

  const save = () => {
    const body: Record<string, unknown> = {};
    for (const [k, v] of changed) {
      const def = items.find((i) => i.key === k);
      body[k] = def?.type === "duration" ? v.trim() : Number(v);
    }
    put.mutate(body, {
      onSuccess: () => {
        setDraft({});
        toast(t("admin.settings.saved"), "success");
      },
    });
  };

  return (
    <div className="space-y-4">
      <PageTitle
        actions={
          <div className="flex gap-2">
            <Button variant="outline" size="sm" disabled={changed.length === 0} onClick={() => setDraft({})}>
              {t("admin.settings.reset")}
            </Button>
            <Button size="sm" disabled={changed.length === 0 || invalid || put.isPending} onClick={save}>
              {t("admin.settings.save", { count: changed.length })}
            </Button>
          </div>
        }
      >
        {t("admin.nav.settings")}
      </PageTitle>
      <p className="text-sm text-muted-foreground">{t("admin.settings.hint")}</p>
      {put.error && (
        <p role="alert" className="text-sm text-destructive">
          {put.error instanceof ApiError ? put.error.message : String(put.error)}
        </p>
      )}
      <Card className="divide-y divide-border p-0">
        {items.map((s) => {
          const value = draft[s.key] ?? show(s.value);
          const err = errs[s.key];
          const id = `setting-${s.key}`;
          return (
            <div key={s.key} className="grid gap-2 p-4 md:grid-cols-[1fr_auto] md:items-center">
              <div className="min-w-0 space-y-0.5">
                <label htmlFor={id} className="font-mono text-sm font-medium">
                  {s.key}
                </label>
                <p className="text-xs text-muted-foreground">
                  {t(`admin.settings.desc.${s.key}`, { defaultValue: "" })}
                </p>
                <p className="text-xs text-muted-foreground">
                  {t("admin.settings.meta", { type: s.type, default: show(s.default) })}
                  {s.type !== "duration"
                    ? ` · ${String(s.min)}–${String(s.max)}`
                    : ` · ≥ ${String(s.min)}${s.zero_off ? ` ${t("admin.settings.orOff")}` : ""}`}
                  {s.updated_at &&
                    ` · ${t("admin.settings.changed", {
                      when: relativeTime(s.updated_at, i18n.language),
                      who: s.updated_by?.name ?? t("admin.settings.system"),
                    })}`}
                </p>
              </div>
              <div className="space-y-1">
                <Input
                  id={id}
                  value={value}
                  placeholder={show(s.default)}
                  inputMode={s.type === "duration" ? "text" : "decimal"}
                  aria-invalid={!!err}
                  aria-describedby={err ? `${id}-err` : undefined}
                  className={`w-40 ${err ? "border-destructive" : ""}`}
                  onChange={(e) => setDraft((d) => ({ ...d, [s.key]: e.target.value }))}
                />
                {err && (
                  <p id={`${id}-err`} className="text-xs text-destructive">
                    {err}
                  </p>
                )}
              </div>
            </div>
          );
        })}
      </Card>
    </div>
  );
}
