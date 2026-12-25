// Admin shell, lazy-loaded (its code isn't in the initial bundle). Pages: T10.
import { useTranslation } from "react-i18next";
import { Navigate } from "react-router";
import { useMe } from "@/api/queries";
import { Loading } from "@/components/Feedback";

export default function AdminPage() {
  const { t } = useTranslation();
  const me = useMe();
  if (me.isPending) return <Loading />;
  if (me.data?.role !== "admin") return <Navigate to="/" replace />;
  return (
    <div className="space-y-2">
      <h1 className="text-xl font-semibold">{t("admin.title")}</h1>
      <p className="text-sm text-muted-foreground">{t("admin.soon")}</p>
    </div>
  );
}
