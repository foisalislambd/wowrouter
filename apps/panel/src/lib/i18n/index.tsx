import { createContext, useCallback, useContext, useEffect, useMemo, useState, type ReactNode } from "react";
import en, { type MessageKey } from "./en";

export type { MessageKey };
/** A locale bundle: any subset of the English keys. Missing keys fall back to English. */
export type Messages = Partial<Record<MessageKey, string>>;

export type LocaleCode = "en" | "bn" | "es" | "fr" | "de" | "pt" | "ru" | "ja" | "ko" | "zh" | "hi" | "ar" | "id" | "tr";

export type LocaleInfo = { code: LocaleCode; label: string; englishName: string; dir: "ltr" | "rtl" };

/**
 * Locale registry. English and Bangla are complete for the extracted key set;
 * the rest cover nav/sections/core actions and fall back to English per-key.
 * See README.md in this folder for exact coverage. Non-English bundles are
 * lazy-loaded (one small chunk each) so the main bundle only carries English.
 */
export const LOCALES: LocaleInfo[] = [
  { code: "en", label: "English", englishName: "English", dir: "ltr" },
  { code: "bn", label: "বাংলা", englishName: "Bangla", dir: "ltr" },
  { code: "es", label: "Español", englishName: "Spanish", dir: "ltr" },
  { code: "fr", label: "Français", englishName: "French", dir: "ltr" },
  { code: "de", label: "Deutsch", englishName: "German", dir: "ltr" },
  { code: "pt", label: "Português", englishName: "Portuguese", dir: "ltr" },
  { code: "ru", label: "Русский", englishName: "Russian", dir: "ltr" },
  { code: "ja", label: "日本語", englishName: "Japanese", dir: "ltr" },
  { code: "ko", label: "한국어", englishName: "Korean", dir: "ltr" },
  { code: "zh", label: "中文", englishName: "Chinese", dir: "ltr" },
  { code: "hi", label: "हिन्दी", englishName: "Hindi", dir: "ltr" },
  { code: "ar", label: "العربية", englishName: "Arabic", dir: "rtl" },
  { code: "id", label: "Bahasa Indonesia", englishName: "Indonesian", dir: "ltr" },
  { code: "tr", label: "Türkçe", englishName: "Turkish", dir: "ltr" },
];

const loaders: Record<Exclude<LocaleCode, "en">, () => Promise<{ default: Messages }>> = {
  bn: () => import("./locales/bn"),
  es: () => import("./locales/es"),
  fr: () => import("./locales/fr"),
  de: () => import("./locales/de"),
  pt: () => import("./locales/pt"),
  ru: () => import("./locales/ru"),
  ja: () => import("./locales/ja"),
  ko: () => import("./locales/ko"),
  zh: () => import("./locales/zh"),
  hi: () => import("./locales/hi"),
  ar: () => import("./locales/ar"),
  id: () => import("./locales/id"),
  tr: () => import("./locales/tr"),
};

/** localStorage key holding the chosen locale code (e.g. "bn"). */
export const LOCALE_STORAGE_KEY = "wowrouter-locale";

const rtlCodes = new Set(["ar", "fa", "he", "ur"]);

export function isLocaleCode(value: string | null | undefined): value is LocaleCode {
  return LOCALES.some((locale) => locale.code === value);
}

/** Stored choice first, then the browser's languages (primary subtag), else English. */
export function detectLocale(): LocaleCode {
  try {
    const stored = localStorage.getItem(LOCALE_STORAGE_KEY);
    if (isLocaleCode(stored)) return stored;
  } catch {
    // localStorage can throw in locked-down contexts; detection still works.
  }
  const candidates = typeof navigator !== "undefined" ? navigator.languages ?? [navigator.language] : [];
  for (const candidate of candidates) {
    const primary = candidate.toLowerCase().split("-")[0];
    if (isLocaleCode(primary)) return primary;
  }
  return "en";
}

export function localeDir(code: LocaleCode): "ltr" | "rtl" {
  return rtlCodes.has(code) ? "rtl" : "ltr";
}

function applyDocumentLocale(code: LocaleCode) {
  document.documentElement.lang = code;
  document.documentElement.dir = localeDir(code);
}

export type Translate = (key: MessageKey, vars?: Record<string, string | number>) => string;

function interpolate(template: string, vars?: Record<string, string | number>) {
  if (!vars) return template;
  return template.replace(/\{(\w+)\}/g, (match, name: string) => (name in vars ? String(vars[name]) : match));
}

export function translate(messages: Messages, key: MessageKey, vars?: Record<string, string | number>) {
  return interpolate(messages[key] ?? en[key] ?? key, vars);
}

type I18nContextValue = {
  locale: LocaleCode;
  setLocale: (code: LocaleCode) => void;
  t: Translate;
};

const I18nContext = createContext<I18nContextValue>({
  locale: "en",
  setLocale: () => {},
  t: (key, vars) => translate({}, key, vars),
});

export function I18nProvider({ children }: { children: ReactNode }) {
  const [locale, setLocaleState] = useState<LocaleCode>(() => detectLocale());
  const [messages, setMessages] = useState<Messages>({});

  useEffect(() => {
    applyDocumentLocale(locale);
    if (locale === "en") {
      setMessages({});
      return;
    }
    let cancel = false;
    loaders[locale]()
      .then((mod) => {
        if (!cancel) setMessages(mod.default);
      })
      .catch(() => {
        // A failed chunk load leaves English fallback in place, never blanks.
        if (!cancel) setMessages({});
      });
    return () => {
      cancel = true;
    };
  }, [locale]);

  const setLocale = useCallback((code: LocaleCode) => {
    try {
      localStorage.setItem(LOCALE_STORAGE_KEY, code);
    } catch {
      // Persistence is best-effort; the switch itself still applies.
    }
    setLocaleState(code);
  }, []);

  const value = useMemo<I18nContextValue>(
    () => ({ locale, setLocale, t: (key, vars) => translate(messages, key, vars) }),
    [locale, setLocale, messages],
  );

  return <I18nContext.Provider value={value}>{children}</I18nContext.Provider>;
}

export function useI18n() {
  return useContext(I18nContext);
}
