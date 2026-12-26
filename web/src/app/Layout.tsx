// App shell: bottom tab bar inside Telegram / on small screens, top nav on
// desktop. Telegram's native back button mirrors router history below the
// root tabs.
import { Bell, Search, Settings, Shield, TrainFront } from "lucide-react";
import { useEffect } from "react";
import { useTranslation } from "react-i18next";
import { NavLink, Outlet, useLocation, useNavigate } from "react-router";
import { useMe } from "@/api/queries";
import { bindBackButton, inTelegram } from "@/lib/platform";
import { cn } from "@/lib/utils";

const tabs = [
  { to: "/", key: "nav.search", icon: Search, end: true },
  { to: "/watches", key: "nav.watches", icon: TrainFront, end: false },
  { to: "/alerts", key: "nav.alerts", icon: Bell, end: false },
  { to: "/settings", key: "nav.settings", icon: Settings, end: false },
] as const;

const rootPaths = new Set(tabs.map((t) => t.to as string));

export function Layout() {
  const { t } = useTranslation();
  const me = useMe();
  const loc = useLocation();
  const navigate = useNavigate();
  const isAdmin = me.data?.role === "admin";

  useEffect(
    () => bindBackButton(!rootPaths.has(loc.pathname), () => void navigate(-1)),
    [loc.pathname, navigate],
  );

  const items = isAdmin
    ? [...tabs, { to: "/admin", key: "nav.admin", icon: Shield, end: false } as const]
    : tabs;

  return (
    <div className="flex min-h-dvh flex-col" style={{ paddingTop: "var(--safe-top)" }}>
      {!inTelegram() && (
        <header className="sticky top-0 z-10 hidden border-b border-border bg-background/90 backdrop-blur md:block">
          <nav className="mx-auto flex max-w-5xl items-center gap-6 px-6 py-3">
            <span className="font-semibold">🚆 {t("app.title")}</span>
            {items.map((tab) => (
              <NavLink
                key={tab.to}
                to={tab.to}
                end={tab.end}
                className={({ isActive }) =>
                  cn("text-sm", isActive ? "text-primary font-medium" : "text-muted-foreground")
                }
              >
                {t(tab.key)}
              </NavLink>
            ))}
          </nav>
        </header>
      )}
      <main className="mx-auto w-full max-w-5xl flex-1 px-4 pb-24 pt-4 md:px-6 md:pb-8">
        <Outlet />
      </main>
      <nav
        className={cn(
          "fixed inset-x-0 bottom-0 z-10 border-t border-border bg-background/95 backdrop-blur",
          !inTelegram() && "md:hidden",
        )}
        style={{ paddingBottom: "var(--safe-bottom)" }}
      >
        <ul className="mx-auto flex max-w-lg justify-around">
          {items.map((tab) => (
            <li key={tab.to} className="min-w-0 flex-1">
              <NavLink
                to={tab.to}
                end={tab.end}
                className={({ isActive }) =>
                  cn(
                    // Equal columns; long (ka) labels truncate instead of overflowing.
                    "flex flex-col items-center gap-0.5 px-1 py-2 text-xs",
                    isActive ? "text-primary" : "text-muted-foreground",
                  )
                }
              >
                <tab.icon className="h-5 w-5" aria-hidden />
                <span className="w-full truncate text-center">{t(tab.key)}</span>
              </NavLink>
            </li>
          ))}
        </ul>
      </nav>
    </div>
  );
}
