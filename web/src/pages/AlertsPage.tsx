import { useTranslation } from "react-i18next";
import { useNotifications } from "@/api/queries";
import { Empty, ErrorBox, Loading } from "@/components/Feedback";
import { Card, CardMeta } from "@/components/ui/card";
import { formatDateTime } from "@/lib/format";

export function AlertsPage() {
  const { t, i18n } = useTranslation();
  const n = useNotifications();
  return (
    <div className="space-y-3">
      <h1 className="text-xl font-semibold">{t("alerts.title")}</h1>
      {n.isPending && <Loading />}
      {n.isError && <ErrorBox error={n.error} onRetry={() => void n.refetch()} />}
      {n.data?.items.length === 0 && <Empty>{t("alerts.empty")}</Empty>}
      {n.data?.items.map((x) => (
        <Card key={x.id} className="space-y-1">
          <CardMeta>{formatDateTime(x.created_at, i18n.language)}</CardMeta>
          <p className="whitespace-pre-line text-sm">{x.text.replace(/<\/?b>/g, "")}</p>
        </Card>
      ))}
    </div>
  );
}
