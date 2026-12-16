export type Language = "en" | "ja";

export function rememberLanguage(language: Language) {
  try {
    document.cookie = "flint-language=" + language + "; Max-Age=31536000; Secure; SameSite=Lax; Path=/";
  } catch { /* Language switching remains available if cookies are disabled. */ }
}

export function browserLanguage(): Language {
  try {
    const prefix = "flint-language=";
    const choice = document.cookie.split(/;\s*/).find(part => part.startsWith(prefix))?.slice(prefix.length);
    if (choice === "en" || choice === "ja") return choice;
  } catch { /* Continue with browser preferences. */ }
  for (const tag of navigator.languages) {
    const primary = tag.split("-")[0].toLowerCase();
    if (primary === "ja" || primary === "en") return primary;
  }
  return "en";
}
