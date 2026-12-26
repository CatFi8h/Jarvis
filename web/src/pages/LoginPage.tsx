// Web landing + login: what the service does, the Telegram Login Widget, and
// an "Open in Telegram" button. (Inside Telegram the app never shows this.)
// The widget only works on the domain set for the bot with BotFather /setdomain.
import { BellRing, CalendarRange, Send, TrainFront } from "lucide-react";
import { useEffect, useRef } from "react";
import { useTranslation } from "react-i18next";
import { useSearchParams } from "react-router";
import { useMeta } from "@/api/queries";
import { Button } from "@/components/ui/button";
import { Card } from "@/components/ui/card";

/** LoginWidget renders Telegram's Login Widget in redirect mode: after the
 *  user confirms, Telegram sends the browser to the callback, which sets the
 *  session cookie and redirects to "/". (The callback mode, data-onauth, needs
 *  eval, which our CSP forbids.) */
function LoginWidget({ bot }: { bot: string }) {
  const ref = useRef<HTMLDivElement>(null);
  useEffect(() => {
    const s = document.createElement("script");
    s.src = "https://telegram.org/js/telegram-widget.js?22";
    s.async = true;
    s.setAttribute("data-telegram-login", bot);
    s.setAttribute("data-size", "large");
    s.setAttribute("data-radius", "12");
    s.setAttribute("data-auth-url", `${window.location.origin}/api/v1/auth/telegram-login/callback`);
    s.setAttribute("data-request-access", "write");
    ref.current?.appendChild(s);
    const el = ref.current;
    return () => el?.replaceChildren();
  }, [bot]);
  return <div ref={ref} className="flex min-h-12 justify-center" />;
}

export function LoginPage() {
  const { t } = useTranslation();
  const meta = useMeta();
  // The login callback redirects back here with ?error=<code> on failure.
  const [params] = useSearchParams();
  const code = params.get("error");
  const error = code ? t(code === "account_banned" ? "login.errorBanned" : "login.errorFailed") : "";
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
            <LoginWidget bot={bot} />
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
