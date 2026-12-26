import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { lazy, Suspense, useEffect } from "react";
import { BrowserRouter, Navigate, Route, Routes, useNavigate } from "react-router";
import { setUnauthorizedHandler } from "@/api/client";
import { useMe } from "@/api/queries";
import { Loading } from "@/components/Feedback";
import { ToastProvider } from "@/components/ui/toast";
import i18n, { pickLang } from "@/i18n";
import { telegramUser } from "@/lib/platform";
import { AlertsPage } from "@/pages/AlertsPage";
import { LoginPage } from "@/pages/LoginPage";
import { NotFoundPage } from "@/pages/NotFoundPage";
import { SearchPage } from "@/pages/SearchPage";
import { SettingsPage } from "@/pages/SettingsPage";
import { WatchDetailPage } from "@/pages/WatchDetailPage";
import { WatchesPage } from "@/pages/WatchesPage";
import { Layout } from "./Layout";

const AdminPage = lazy(() => import("@/pages/admin/AdminPage"));

export function createQueryClient(): QueryClient {
  return new QueryClient({
    defaultOptions: { queries: { staleTime: 15_000, refetchOnWindowFocus: true, retry: 1 } },
  });
}

/** Session wires 401 → /login (web) and the server-side language. */
function Session() {
  const navigate = useNavigate();
  const me = useMe();
  useEffect(() => setUnauthorizedHandler(() => void navigate("/login", { replace: true })), [navigate]);
  useEffect(() => {
    const lang = pickLang(me.data?.lang, telegramUser()?.language_code, navigator.language);
    if (me.data && i18n.language !== lang) void i18n.changeLanguage(lang);
  }, [me.data]);
  return null;
}

export function AppRoutes() {
  return (
    <Routes>
      <Route path="/login" element={<LoginPage />} />
      <Route element={<Layout />}>
        <Route index element={<SearchPage />} />
        <Route path="explore" element={<Navigate to="/?view=calendar" replace />} />
        <Route path="watches" element={<WatchesPage />} />
        <Route path="watches/:id" element={<WatchDetailPage />} />
        <Route path="alerts" element={<AlertsPage />} />
        <Route path="settings" element={<SettingsPage />} />
        <Route
          path="admin/*"
          element={
            <Suspense fallback={<Loading />}>
              <AdminPage />
            </Suspense>
          }
        />
        <Route path="*" element={<NotFoundPage />} />
      </Route>
    </Routes>
  );
}

export function App({ queryClient = createQueryClient() }: { queryClient?: QueryClient }) {
  return (
    <QueryClientProvider client={queryClient}>
      <ToastProvider>
        <BrowserRouter>
          <Session />
          <AppRoutes />
        </BrowserRouter>
      </ToastProvider>
    </QueryClientProvider>
  );
}
