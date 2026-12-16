export const languages = {
  en: "English",
  ja: "日本語",
  es: "Español",
  fr: "Français",
} as const;

export type Language = keyof typeof languages;

export function isLanguage(value: unknown): value is Language {
  return typeof value === "string" && Object.hasOwn(languages, value);
}

export function rememberLanguage(language: Language) {
  try {
    document.cookie = "flint-language=" + language + "; Max-Age=31536000; Secure; SameSite=Lax; Path=/";
  } catch { /* Language switching remains available if cookies are disabled. */ }
}

export function browserLanguage(): Language {
  try {
    const prefix = "flint-language=";
    const choices = document.cookie.split(/;\s*/).filter(part => part.startsWith(prefix));
    const choice = choices.length === 1 && choices[0].slice(prefix.length);
    if (isLanguage(choice)) return choice;
  } catch { /* Continue with browser preferences. */ }
  for (const tag of navigator.languages) {
    const primary = tag.split("-")[0].toLowerCase();
    if (isLanguage(primary)) return primary;
  }
  return "en";
}
