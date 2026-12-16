import { api, list, object, text } from "./http";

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
    profile,
    passkeys: list(data.passkeys).map((key) => text(object(key).id)),
  };
}

export type Account = Awaited<ReturnType<typeof getAccount>>;

function client(value: unknown) {
  const data = object(value);
  return {
    id: text(data.client_id),
    name: text(data.client_name || data.client_id),
    claims: list(data.claims).map(text),
  };
}

export async function connections(signal: AbortSignal) {
  const data = await api("consents", signal);
  return list(data.clients).map(client);
}

export async function requestDetails(flow: string, signal: AbortSignal) {
  const data = await api("consent?" + new URLSearchParams({ flow }), signal);
  return { ...client(data), scopes: list(data.scopes).map(text), email: text(data.email) };
}
