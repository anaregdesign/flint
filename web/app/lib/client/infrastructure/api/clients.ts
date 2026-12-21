import { api, list, object, text, RequestError } from "./http";

function client(value: unknown) {
  const row = object(value);
  const method = text(row.token_endpoint_auth_method);
  if (method !== "client_secret_basic" && method !== "private_key_jwt" && method !== "none") throw new RequestError(502);
  return {
    management: row.management_uri ? text(row.management_uri) : undefined,
    support: row.support_uri ? text(row.support_uri) : undefined,
    events: row.events_uri ? text(row.events_uri) : undefined,
    logout: row.backchannel_logout_uri ? text(row.backchannel_logout_uri) : undefined,
    after: list(row.post_logout_redirect_uris).map(text),
    resource: row.resource_client_id ? text(row.resource_client_id) : undefined,
    refresh: row.allow_refresh === true, recovery: row.check_recovery === true,
    id: text(row.client_id), name: text(row.client_name), version: text(row.version),
    enabled: row.enabled === true, firstParty: row.first_party === true,
    selfService: row.self_service === true, owner: row.self_service === true ? undefined : text(row.owner), method,
    redirects: list(row.redirect_uris).map(text), scopes: list(row.scopes).map(text),
    claims: list(row.claims).map(text), jwks: row.jwks ? object(row.jwks) : undefined,
  };
}

export type Client = ReturnType<typeof client>;

export async function inventory(signal: AbortSignal) {
  const data = await api("admin/clients", signal);
  return {
    clients: list(data.clients).map(client),
    keys: list(data.keys).map(item => {
      const row = object(item);
      return { id: text(row.kid), alg: text(row.alg), active: row.active === true,
        keepUntil: row.keep_until ? text(row.keep_until) : undefined };
    }),
  };
}

export async function ownedClients(signal: AbortSignal) {
  const data = await api("clients", signal);
  const issuer = text(data.issuer);
  const clients = list(data.clients).map(client);
  if (issuer !== window.location.origin || clients.some(c => !c.selfService)) throw new RequestError(502);
  return { issuer, clients };
}

export async function updateClient(path: "admin/clients" | "clients", signal: AbortSignal, body: object) {
  const data = await api(path, signal, body);
  return { id: text(object(data.client).client_id), secret: data.client_secret ? text(data.client_secret) : undefined };
}
