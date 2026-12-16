import { createContext, useContext } from "react";
import { api } from "../infrastructure/api/http";
import type { Appearance } from "../infrastructure/api/appearance";
import { browserLanguage, isLanguage, type Language } from "../infrastructure/browser/language";
import { phrases } from "./phrases";
import { adminText } from "./adminText";
import { es } from "./es";
import { fr } from "./fr";

const ja = { ...phrases, ...adminText };
const translations = { ja, es, fr };
export type Message = keyof typeof ja;

export async function initialLanguage(signal: AbortSignal): Promise<Language> {
  try {
    const { language } = await api("language", signal);
    if (isLanguage(language)) return language;
  } catch { /* The static UI can still provide local guidance if the API is down. */ }
  return browserLanguage();
}

export const LanguageContext = createContext<{
  language: Language;
  choose: (language: Language) => void;
  appearance?: Appearance;
}>({ language: "en", choose: () => {} });

export function useLanguage() {
  const { language, choose, appearance } = useContext(LanguageContext);
  const displayName = appearance?.displayName ?? (typeof window === "undefined" ? "" : window.location.host);
  const t = (message: Message) => (language === "en" ? message : translations[language][message])
    .replaceAll("{service}", () => displayName);
  const pageTitle = (title: string) => displayName ? title + " · " + displayName : title;
  return { language, choose, t, displayName, appearance, pageTitle };
}
