// Platform detection and Telegram Mini App integration. Inside Telegram we
// authenticate every API call with the raw initData and follow the client's
// theme; in a browser we use the session cookie and our own light/dark toggle.
import {
  backButton,
  hapticFeedback,
  init,
  isTMA,
  miniApp,
  retrieveRawInitData,
  themeParams,
  viewport,
} from "@tma.js/sdk-react";

export interface TelegramUser {
  id: number;
  first_name?: string;
  language_code?: string;
}

let telegram = false;

/** inTelegram reports whether the app runs as a Telegram Mini App. */
export function inTelegram(): boolean {
  return telegram;
}

/** initData is the raw Mini App initData ("" outside Telegram). */
export function initData(): string {
  if (!telegram) return "";
  try {
    return retrieveRawInitData() ?? "";
  } catch {
    return "";
  }
}

/** telegramUser is the user from initData (unsigned view; the server verifies). */
export function telegramUser(): TelegramUser | null {
  const raw = initData();
  if (!raw) return null;
  const user = new URLSearchParams(raw).get("user");
  if (!user) return null;
  try {
    return JSON.parse(user) as TelegramUser;
  } catch {
    return null;
  }
}

function safe(fn: () => void): void {
  try {
    fn();
  } catch {
    // Older clients lack some methods; the app works without them.
  }
}

/** setupPlatform initializes the Telegram SDK when running inside Telegram. */
export function setupPlatform(): void {
  telegram = isTMA();
  const root = document.documentElement;
  if (!telegram) {
    applyBrowserTheme();
    return;
  }
  root.classList.add("tg");
  safe(() => init());
  safe(() => {
    miniApp.mount();
    themeParams.bindCssVars();
    miniApp.bindCssVars();
    const sync = () => root.classList.toggle("dark", themeParams.isDark());
    sync();
    themeParams.isDark.subscribe(sync);
  });
  safe(() => backButton.mount());
  safe(() => {
    void viewport.mount().then(() => {
      viewport.bindCssVars();
      viewport.expand();
    });
  });
  safe(() => miniApp.ready());
}

export type ThemeChoice = "system" | "light" | "dark";
const themeKey = "jarvis.theme";

export function themeChoice(): ThemeChoice {
  const v = localStorage.getItem(themeKey);
  return v === "light" || v === "dark" ? v : "system";
}

/** setThemeChoice is the browser light/dark toggle (Telegram decides inside Telegram). */
export function setThemeChoice(choice: ThemeChoice): void {
  if (choice === "system") localStorage.removeItem(themeKey);
  else localStorage.setItem(themeKey, choice);
  applyBrowserTheme();
}

function applyBrowserTheme(): void {
  const choice = themeChoice();
  const dark =
    choice === "dark" || (choice === "system" && window.matchMedia("(prefers-color-scheme: dark)").matches);
  document.documentElement.classList.toggle("dark", dark);
}

/** haptic gives tactile feedback inside Telegram (no-op elsewhere). */
export const haptic = {
  success: () => telegram && safe(() => hapticFeedback.notificationOccurred("success")),
  error: () => telegram && safe(() => hapticFeedback.notificationOccurred("error")),
  tap: () => telegram && safe(() => hapticFeedback.impactOccurred("light")),
};

/** showBackButton toggles Telegram's native back button; returns an unsubscribe. */
export function bindBackButton(visible: boolean, onBack: () => void): () => void {
  if (!telegram) return () => undefined;
  let off: () => void = () => undefined;
  safe(() => {
    if (visible) backButton.show();
    else backButton.hide();
    off = backButton.onClick(onBack);
  });
  return off;
}

/** openLink opens an external page (Telegram's in-app browser inside Telegram). */
export function openExternal(url: string): void {
  window.open(url, "_blank", "noopener");
}
