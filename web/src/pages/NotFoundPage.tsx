import { useTranslation } from "react-i18next";
import { Link } from "react-router";

export function NotFoundPage() {
  const { t } = useTranslation();
  return (
    <div className="space-y-3 py-12 text-center">
      <h1 className="text-xl font-semibold">{t("notFound.title")}</h1>
      <Link to="/" className="text-primary underline">
        {t("notFound.home")}
      </Link>
    </div>
  );
}
