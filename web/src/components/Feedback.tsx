import { useTranslation } from "react-i18next";
import { Button } from "@/components/ui/button";

export function Loading() {
  const { t } = useTranslation();
  return <p className="py-8 text-center text-sm text-muted-foreground">{t("common.loading")}</p>;
}

export function ErrorBox({ error, onRetry }: { error: unknown; onRetry?: () => void }) {
  const { t } = useTranslation();
  const message = error instanceof Error ? error.message : String(error);
  return (
    <div className="space-y-3 py-8 text-center">
      <p className="text-sm text-destructive">{t("common.error", { message })}</p>
      {onRetry && (
        <Button variant="outline" size="sm" onClick={onRetry}>
          {t("common.retry")}
        </Button>
      )}
    </div>
  );
}

export function Empty({ children }: { children: string }) {
  return <p className="py-8 text-center text-sm text-muted-foreground">{children}</p>;
}
