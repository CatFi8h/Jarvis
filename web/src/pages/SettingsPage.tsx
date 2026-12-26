import { LogOut, Send } from "lucide-react";
import { useState, type ReactNode } from "react";
import { useTranslation } from "react-i18next";
import { useNavigate } from "react-router";
import { useLogout, useMe, useMeta, usePatchMe } from "@/api/queries";
import { Button } from "@/components/ui/button";
import { Card } from "@/components/ui/card";
import { Skeleton } from "@/components/ui/skeleton";
import { languages, type Lang } from "@/i18n";
import { inTelegram, setThemeChoice, themeChoice, type ThemeChoice } from "@/lib/platform";

const langNames: Record<Lang, string> = { en: "English", ru: "Русский", ka: "ქართული" };

function Row({ title, hint, children }: { title: string; hint?: string; children: ReactNode }) {
  return (
    <div className="flex items-center justify-between gap-3">
      <div className="min-w-0 flex-1">
        <p className="text-sm font-medium">{title}</p>
        {hint && <p className="text-xs text-muted-foreground">{hint}</p>}
      </div>
      {children}
    </div>
  );
}

function Toggle({ on, label, onChange }: { on: boolean; label: string; onChange: (v: boolean) => void }) {
  return (
    <button
      type="button"
      role="switch"
      aria-checked={on}
      aria-label={label}
      onClick={() => onChange(!on)}
      className={`relative h-6 w-11 shrink-0 rounded-full transition-colors duration-150 ${on ? "bg-primary" : "bg-muted-foreground/30"}`}
    >
      <span
        className={`absolute left-0 top-0.5 h-5 w-5 rounded-full bg-white shadow transition-transform duration-150 ${on ? "translate-x-5" : "translate-x-0.5"}`}
      />
    </button>
  );
}

export function SettingsPage() {
  const { t, i18n } = useTranslation();
  const me = useMe();
  const meta = useMeta();
  const patch = usePatchMe();
  const logout = useLogout();
  const navigate = useNavigate();
  const [theme, setTheme] = useState<ThemeChoice>(themeChoice());
  const bot = meta.data?.bot_username;

  return (
    <div className="space-y-4">
      <h1 className="text-xl font-semibold">{t("settings.title")}</h1>
      {me.isPending ? (
        <Skeleton className="h-4 w-40" />
      ) : (
        me.data && (
          <p className="text-sm text-muted-foreground">
            {t("settings.account", { name: me.data.first_name ?? me.data.username ?? me.data.telegram_id })}
          </p>
        )
      )}

      <Card className="space-y-3">
        <Row title={t("settings.language")}>
          <div className="flex flex-wrap justify-end gap-2">
            {languages.map((l) => (
              <Button
                key={l}
                size="sm"
                variant={i18n.language === l ? "default" : "outline"}
                onClick={() => {
                  void i18n.changeLanguage(l);
                  patch.mutate({ lang: l });
                }}
              >
                {langNames[l]}
              </Button>
            ))}
          </div>
        </Row>
      </Card>

      <Card className="space-y-4">
        <Row title={t("settings.muteAll")} hint={t("settings.muteAllHint")}>
          <Toggle
            label={t("settings.muteAll")}
            on={me.data?.prefs.alerts_muted ?? false}
            onChange={(v) => patch.mutate({ alerts_muted: v })}
          />
        </Row>
        <Row title={t("settings.heartbeat")} hint={t("settings.heartbeatHint")}>
          <Toggle
            label={t("settings.heartbeat")}
            on={!(me.data?.prefs.heartbeat_off ?? false)}
            onChange={(v) => patch.mutate({ heartbeat_off: !v })}
          />
        </Row>
        {patch.isError && (
          <p role="alert" className="text-sm text-destructive">
            {patch.error.message}
          </p>
        )}
      </Card>

      <Card className="space-y-3">
        <Row title={t("settings.theme")} hint={inTelegram() ? t("settings.themeTelegram") : undefined}>
          {!inTelegram() && (
            <div className="flex flex-wrap gap-2">
              {(["system", "light", "dark"] as const).map((c) => (
                <Button
                  key={c}
                  size="sm"
                  variant={theme === c ? "default" : "outline"}
                  onClick={() => {
                    setThemeChoice(c);
                    setTheme(c);
                  }}
                >
                  {t(
                    c === "system"
                      ? "settings.themeSystem"
                      : c === "light"
                        ? "settings.themeLight"
                        : "settings.themeDark",
                  )}
                </Button>
              ))}
            </div>
          )}
        </Row>
      </Card>

      {!inTelegram() && (
        <div className="flex flex-wrap gap-2">
          {bot && (
            <Button asChild variant="secondary">
              <a href={`https://t.me/${bot}`} target="_blank" rel="noopener">
                <Send className="h-4 w-4" aria-hidden /> {t("settings.openTelegram")}
              </a>
            </Button>
          )}
          <Button
            variant="outline"
            disabled={logout.isPending}
            onClick={() =>
              logout.mutate(undefined, { onSettled: () => void navigate("/login", { replace: true }) })
            }
          >
            <LogOut className="h-4 w-4" aria-hidden /> {t("settings.logout")}
          </Button>
        </div>
      )}
    </div>
  );
}
