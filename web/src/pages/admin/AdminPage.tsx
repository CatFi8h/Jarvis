// Admin panel, lazy-loaded (its code isn't in the initial bundle). The API
// enforces RequireAdmin; this guard only keeps non-admins out of the UI.
import { useTranslation } from "react-i18next";
import { Navigate, NavLink, Route, Routes } from "react-router";
import { useMe } from "@/api/queries";
import { Loading } from "@/components/Feedback";
import { cn } from "@/lib/utils";
import { AuditPage } from "./AuditPage";
import { BroadcastPage } from "./BroadcastPage";
import { DashboardPage } from "./DashboardPage";
import { PollRunsPage } from "./PollRunsPage";
import { AdminSettingsPage } from "./SettingsPage";
import { UsersPage } from "./UsersPage";
import { AdminWatchesPage } from "./WatchesPage";

const sections = [
  { to: "", key: "admin.nav.dashboard", end: true },
  { to: "users", key: "admin.nav.users" },
  { to: "watches", key: "admin.nav.watches" },
  { to: "polls", key: "admin.nav.polls" },
  { to: "settings", key: "admin.nav.settings" },
  { to: "audit", key: "admin.nav.audit" },
  { to: "broadcast", key: "admin.nav.broadcast" },
] as const;

export default function AdminPage() {
  const { t } = useTranslation();
  const me = useMe();
  if (me.isPending) return <Loading />;
  if (me.data?.role !== "admin") return <Navigate to="/" replace />;
  return (
    <div className="space-y-5">
      <nav aria-label={t("admin.title")} className="-mx-4 overflow-x-auto px-4 [scrollbar-width:none]">
        <ul className="flex gap-1 rounded-lg bg-muted p-1 text-sm">
          {sections.map((s) => (
            <li key={s.to} className="shrink-0">
              <NavLink
                to={s.to === "" ? "/admin" : `/admin/${s.to}`}
                end={"end" in s}
                className={({ isActive }) =>
                  cn(
                    "block rounded-md px-3 py-1.5 transition-colors duration-150",
                    isActive ? "bg-background font-medium shadow-sm" : "text-muted-foreground",
                  )
                }
              >
                {t(s.key)}
              </NavLink>
            </li>
          ))}
        </ul>
      </nav>
      <Routes>
        <Route index element={<DashboardPage />} />
        <Route path="users" element={<UsersPage />} />
        <Route path="watches" element={<AdminWatchesPage />} />
        <Route path="polls" element={<PollRunsPage />} />
        <Route path="settings" element={<AdminSettingsPage />} />
        <Route path="audit" element={<AuditPage />} />
        <Route path="broadcast" element={<BroadcastPage />} />
        <Route path="*" element={<Navigate to="/admin" replace />} />
      </Routes>
    </div>
  );
}
