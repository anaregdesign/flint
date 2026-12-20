import { isLanguage } from "../browser/language";
import { api, list, object, text, RequestError } from "./http";
import { publication } from "./terms";

export function safeLink(value: unknown) {
  if (typeof value !== "string" || !value) return;
  try {
    const url = new URL(value);
    if (url.protocol === "https:" && !url.username && !url.password) return url.href;
  } catch { /* Ignore unavailable links. */ }
}

export async function support(signal: AbortSignal) {
  return safeLink((await api("support", signal)).support_url);
}

function deletion(value: unknown) {
  const data = object(value);
  const services = Object.entries(object(data.services)).map(([id, item]) => {
    const row = object(item);
    const status = text(row.status);
    if (status !== "pending" && status !== "confirmed" && status !== "follow-up") throw new RequestError(502);
    return { id, status, updated: text(row.updated) } as const;
  });
  return {
    id: text(data.id), version: text(data.version), account: text(data.account), requested: text(data.requested),
    services, deleted: data.deleted === true, closed: !!data.closed,
  };
}
export type Deletion = ReturnType<typeof deletion>;

export async function center(signal: AbortSignal) {
  const data = await api("center", signal);
  const terms = object(data.terms);
  return {
    account: text(data.account),
    terms: { ...publication(terms), version: text(terms.version) },
    required: data.terms_required === true,
    accepted: list(data.accepted).map(item => {
      const row = object(item);
      return { at: text(row.at), version: text(row.version) };
    }).at(-1),
    notice: publication(object(data.notice)),
    deletion: data.deletion ? deletion(data.deletion) : undefined,
  };
}

export async function cases(signal: AbortSignal, cursor?: string) {
  // A bounded inventory scan can return an empty page before reaching
  // any cases. Follow up to four pages per interaction, like the dashboard.
  for (let i = 1; ; i++) {
    const data = await api("admin/deletions/read", signal, { cursor });
    const items = list(data.items).map(deletion);
    cursor = data.cursor ? text(data.cursor) : undefined;
    if (items.length || !cursor || i === 4) return { items, cursor };
  }
}

export async function review(signal: AbortSignal, body: object) {
  return deletion(await api("admin/deletions", signal, body));
}

export async function announcement(signal: AbortSignal, body?: object) {
  const data = await api("admin/announcement", signal, body);
  return { ...publication(data), version: text(data.version) };
}

export async function acceptedEdition(signal: AbortSignal, account: string, version: string) {
  const data = await api("accepted-terms", signal, { account, version });
  const decision = object(data.decision);
  const edition = publication(object(data.edition));
  const language = decision.language;
  if (decision.version !== version || !isLanguage(language)) throw new RequestError(502);
  return {
    language, version, at: text(decision.at), body: text(edition.texts[language]),
    previous: decision.previous ? text(decision.previous) : "",
  };
}

export async function acceptTerms(signal: AbortSignal, account: string, version: string, language: string) {
  await api("accept-terms", signal, { account, version, language });
}

export function protectedRequest(signal: AbortSignal, action: "export" | "request-deletion", proof: string, account: string) {
  return api(action, signal, { proof, account });
}
