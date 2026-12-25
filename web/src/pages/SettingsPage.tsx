import { useState } from "react";
import { useTranslation } from "react-i18next";
import { useMe, usePatchMe } from "@/api/queries";
import { Button } from "@/components/ui/button";
import { Card, CardMeta } from "@/components/ui/card";
import { languages, type Lang } from "@/i18n";
import { inTelegram, setThemeChoice, themeChoice, type ThemeChoice } from "@/lib/platform";

const langNames: Record<Lang, string> = { en: "English", ru: "Русский", ka: "ქართული" };

export function SettingsPage() {
  const { t, i18n } = useTranslation();
  const me = useMe();
  const patch = usePatchMe();
  const [theme, setTheme] = useState<ThemeChoice>(themeChoice());

  return (
    <div className="space-y-4">
      <h1 className="text-xl font-semibold">{t("settings.title")}</h1>
      {me.data && (
        <CardMeta>
          {t("settings.account", { name: me.data.first_name ?? me.data.username ?? me.data.telegram_id })}
        </CardMeta>
      )}
      <Card className="space-y-2">
        <h2 className="text-sm font-medium">{t("settings.language")}</h2>
        <div className="flex gap-2">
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
      </Card>
      <Card className="space-y-2">
        <h2 className="text-sm font-medium">{t("settings.theme")}</h2>
        {inTelegram() ? (
          <CardMeta>{t("settings.themeTelegram")}</CardMeta>
        ) : (
          <div className="flex gap-2">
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
      </Card>
    </div>
  );
}
