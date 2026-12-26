// Web landing + login: what the service does, the Telegram Login Widget, and
// an "Open in Telegram" button. (Inside Telegram the app never shows this.)
// The widget only works on the domain set for the bot with BotFather /setdomain.
import { BellRing, CalendarRange, Send, TrainFront } from "lucide-react";
import { useEffect, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { useNavigate } from "react-router";
import { useQueryClient } from "@tanstack/react-query";
import { ApiError } from "@/api/client";
import { loginWithWidget, useMeta } from "@/api/queries";
import { Button } from "@/components/ui/button";
import { Card } from "@/components/ui/card";

declare global {
  interface Window {
    onTelegramAuth?: (user: Record<string, string | number>) => void;
  }
}

function LoginWidget({ bot, onError }: { bot: string; onError: (msg: string) => void }) {
  const ref = useRef<HTMLDivElement>(null);
  const navigate = useNavigate();
  const qc = useQueryClient();
  useEffect(() => {
    window.onTelegramAuth = (user) => {
      loginWithWidget(user)
        .then(() => qc.invalidateQueries().then(() => navigate("/", { replace: true })))
        .catch((e: unknown) => onError(e instanceof ApiError ? e.message : String(e)));
    };
    const s = document.createElement("script");
    s.src = "https://telegram.org/js/telegram-widget.js?22";
    s.async = true;
    s.setAttribute("data-telegram-login", bot);
    s.setAttribute("data-size", "large");
    s.setAttribute("data-radius", "12");
    s.setAttribute("data-onauth", "onTelegramAuth(user)");
    s.setAttribute("data-request-access", "write");
    ref.current?.appendChild(s);
    const el = ref.current;
    return () => {
      delete window.onTelegramAuth;
      el?.replaceChildren();
    };
  }, [bot, navigate, onError, qc]);
  return <div ref={ref} className="flex min-h-12 justify-center" />;
}

export function LoginPage() {
  const { t } = useTranslation();
  const meta = useMeta();
  const [error, setError] = useState("");
  const bot = meta.data?.bot_username ?? ""; // /meta is public

  const features = [
    { icon: TrainFront, key: "login.f1" },
    { icon: BellRing, key: "login.f2" },
    { icon: CalendarRange, key: "login.f3" },
  ] as const;

  return (
    <div className="mx-auto grid min-h-dvh max-w-5xl items-center gap-8 px-6 py-10 md:grid-cols-2">
      <section className="space-y-6">
        <p className="text-5xl" aria-hidden>
          🚆
        </p>
        <h1 className="text-3xl font-semibold tracking-tight">{t("login.hero")}</h1>
        <p className="text-muted-foreground">{t("login.sub")}</p>
        <ul className="space-y-3">
          {features.map((f) => (
            <li key={f.key} className="flex items-start gap-3">
              <f.icon className="mt-0.5 h-5 w-5 shrink-0 text-primary" aria-hidden />
              <span className="text-sm">{t(f.key)}</span>
            </li>
          ))}
        </ul>
      </section>
      <section className="space-y-4">
        <img
          src="/landing-preview.png"
          alt={t("login.screenshotAlt")}
          width={462}
          height={1000}
          loading="lazy"
          className="mx-auto hidden max-h-96 w-auto rounded-xl shadow-xl md:block"
        />
        <Card className="space-y-4 text-center">
          <h2 className="font-semibold">{t("login.title")}</h2>
          {bot ? (
            <LoginWidget bot={bot} onError={setError} />
          ) : (
            <p className="text-sm text-muted-foreground">{t("login.widgetUnavailable")}</p>
          )}
          {error && (
            <p role="alert" className="text-sm text-destructive">
              {error}
            </p>
          )}
          {bot && (
            <Button asChild variant="secondary" className="w-full">
              <a href={`https://t.me/${bot}`} target="_blank" rel="noopener">
                <Send className="h-4 w-4" aria-hidden /> {t("login.openBot")}
              </a>
            </Button>
          )}
        </Card>
      </section>
    </div>
  );
}
