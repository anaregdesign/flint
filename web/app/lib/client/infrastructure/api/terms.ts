import { isLanguage, type Language } from "../browser/language";
import { api, object, RequestError, text } from "./http";

export type Publication = {
  default_language: Language | "";
  texts: Partial<Record<Language, string>>;
};

export const maxTermsBytes = 16 * 1024;
export const termsBytes = (body: string) => new TextEncoder().encode(body).length;
export function validTerms(body: string) {
  return termsBytes(body) <= maxTermsBytes && /[\p{L}\p{N}\p{P}\p{S}]/u.test(body)
    && !/[\uFFFD\p{Bidi_Control}\p{Cs}]/u.test(body) && !/\p{Cc}/u.test(body.replace(/[\t\r\n]/g, ""));
}

// Only the explicit empty publication selects the built-in terms. A malformed
// or incomplete response must not silently replace a custom publication.
export function publication(data: Record<string, unknown>): Publication {
  const fallback = data.default_language;
  const texts: Publication["texts"] = {};
  for (const [key, value] of Object.entries(object(data.texts))) {
    if (!isLanguage(key) || typeof value !== "string" || !validTerms(value)) {
      throw new RequestError(502);
    }
    texts[key] = value;
  }
  if (fallback === "" && !Object.keys(texts).length) return { default_language: "", texts };
  if (!isLanguage(fallback) || !texts[fallback]) throw new RequestError(502);
  return { default_language: fallback, texts };
}

export async function readTerms(signal: AbortSignal) {
  return publication(await api("terms", signal));
}

export async function readAdminTerms(signal: AbortSignal) {
  const data = await api("admin/terms", signal);
  return { ...publication(data), version: text(data.version) };
}

export type AdminTerms = Awaited<ReturnType<typeof readAdminTerms>>;

export async function updateTerms(signal: AbortSignal, change: AdminTerms, proof: string) {
  await api("admin/terms", signal, { ...change, proof });
}
