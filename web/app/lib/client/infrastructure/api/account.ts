import { safeLink } from "./center";
import { api, list, object, RequestError, text } from "./http";

export const profileFields = ["nickname", "picture", "locale", "zoneinfo"] as const;

export type Profile = Partial<Record<typeof profileFields[number], string>>;

export async function getAccount(signal: AbortSignal) {
  const data = await api("account", signal);
  const values = object(data.profile ?? {});
  const profile: Profile = {};
  for (const field of profileFields) {
    if (values[field] != null) profile[field] = text(values[field]);
  }
  return {
    id: text(data.id),
    avatarSeed: text(data.avatar_seed),
    email: text(data.email),
    admin: data.admin === true,
    staff: typeof data.staff === "string" ? data.staff : "", hasAvatar: data.has_avatar === true,
    recoveryLocked: data.recovery_locked === true,
    profile,
    passkeys: list(data.passkeys).map((key) => {
      const row = object(key);
      return {
        id: text(row.id),
        label: row.label ? text(row.label) : "",
        createdAt: row.created_at ? text(row.created_at) : undefined,
      };
    }),
  };
}

export type Account = Awaited<ReturnType<typeof getAccount>>;

export async function sessionPage(signal: AbortSignal, cursor?: string) {
  const data = await api("security", signal, { action: "sessions", cursor });
  return {
    items: list(data.sessions).map((item) => {
      const row = object(item);
      return {
        id: text(row.id), authTime: text(row.auth_time), lastActivity: text(row.last_activity),
        expires: text(row.expires), current: row.current === true,
      };
    }),
    cursor: data.next ? text(data.next) : undefined,
  };
}

function destination(data: Record<string, unknown>, field: "redirect_uri" | "redirect_origin") {
  const url = new URL(text(data[field]));
  if (typeof data.self_service !== "boolean" || url.protocol !== "https:" || url.username || url.password) {
    throw new RequestError(502);
  }
  return { origin: url.origin, selfService: data.self_service };
}

export async function requestingApp(flow: string, signal: AbortSignal) {
  const data = await api("flow?" + new URLSearchParams({ flow }), signal);
  return { id: text(data.client_id), name: text(data.client_name), ...destination(data, "redirect_origin") };
}

function client(value: unknown) {
  const data = object(value);
  return {
    id: text(data.client_id),
    name: text(data.client_name || data.client_id),
    claims: list(data.claims).map(text),
    management: safeLink(data.management_uri), support: safeLink(data.support_uri),
  };
}

export async function connections(signal: AbortSignal) {
  const data = await api("consents", signal);
  return list(data.clients).map(item => {
    const row = object(item);
    return { ...client(row), origin: row.self_service === true ? destination(row, "redirect_origin").origin : undefined };
  });
}

export async function requestDetails(flow: string, signal: AbortSignal) {
  const data = await api("consent?" + new URLSearchParams({ flow }), signal);
  return { ...client(data), ...destination(data, "redirect_uri"), scopes: list(data.scopes).map(text), email: text(data.email),
    termsAccount: data.terms_required === true ? text(data.terms_account) : undefined,
    resource: data.resource ? text(data.resource) : undefined };
}
