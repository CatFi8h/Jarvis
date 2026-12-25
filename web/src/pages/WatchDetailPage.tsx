// /watches/:id — deep-linkable watch view (T09 adds the seat history chart).
import { useTranslation } from "react-i18next";
import { useParams } from "react-router";
import { ApiError } from "@/api/client";
import { useWatch } from "@/api/queries";
import { ErrorBox, Loading } from "@/components/Feedback";
import { WatchCard } from "./WatchesPage";

export function WatchDetailPage() {
  const { t } = useTranslation();
  const id = Number(useParams().id);
  const w = useWatch(id);
  if (w.isPending) return <Loading />;
  if (w.isError) {
    return w.error instanceof ApiError && w.error.status === 404 ? (
      <p className="py-8 text-center text-sm text-muted-foreground">{t("watches.notFound")}</p>
    ) : (
      <ErrorBox error={w.error} onRetry={() => void w.refetch()} />
    );
  }
  return <WatchCard w={w.data} />;
}
