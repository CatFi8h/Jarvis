// i18next with lazily loaded JSON catalogs (en is the source; ru/ka must have
// every key — see i18n.test.ts). Language: me.lang (server) → Telegram
// language_code → browser → en.
import i18n from "i18next";
import resourcesToBackend from "i18next-resources-to-backend";
import { initReactI18next } from "react-i18next";
import { telegramUser } from "@/lib/platform";

export const languages = ["en", "ru", "ka"] as const;
export type Lang = (typeof languages)[number];

export function pickLang(...candidates: (string | undefined | null)[]): Lang {
  for (const c of candidates) {
    const two = c?.slice(0, 2).toLowerCase();
    if (two && (languages as readonly string[]).includes(two)) return two as Lang;
  }
  return "en";
}

export function initialLang(): Lang {
  return pickLang(telegramUser()?.language_code, navigator.language);
}

export async function setupI18n(lng: Lang = initialLang()): Promise<void> {
  await i18n
    .use(resourcesToBackend((lang: string) => import(`./locales/${lang}.json`)))
    .use(initReactI18next)
    .init({ lng, fallbackLng: "en", supportedLngs: [...languages], interpolation: { escapeValue: false } });
  document.documentElement.lang = lng;
  i18n.on("languageChanged", (l) => (document.documentElement.lang = l));
}

export default i18n;
