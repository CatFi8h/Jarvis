// Placeholder until the Telegram Login Widget lands (T09).
import { useTranslation } from "react-i18next";
import { Card, CardMeta, CardTitle } from "@/components/ui/card";

export function LoginPage() {
  const { t } = useTranslation();
  return (
    <div className="mx-auto flex min-h-dvh max-w-sm items-center p-6">
      <Card className="w-full space-y-3 text-center">
        <p className="text-4xl">🚆</p>
        <CardTitle>{t("login.title")}</CardTitle>
        <CardMeta>{t("login.text")}</CardMeta>
      </Card>
    </div>
  );
}
