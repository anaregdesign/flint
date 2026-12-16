import { api, list, object, text, RequestError } from "./http";

function client(value: unknown) {
  const row = object(value);
  const method = text(row.token_endpoint_auth_method);
  if (method !== "client_secret_basic" && method !== "private_key_jwt") throw new RequestError(502);
  return {
    id: text(row.client_id), name: text(row.client_name), version: text(row.version),
    enabled: row.enabled === true, firstParty: row.first_party === true,
    sector: text(row.sector), owner: text(row.sector_owner), method,
    manifest: row.sector_identifier_uri ? text(row.sector_identifier_uri) : undefined,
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

export async function updateClient(signal: AbortSignal, body: object) {
  const data = await api("admin/clients", signal, body);
  return { id: text(object(data.client).client_id), secret: data.client_secret ? text(data.client_secret) : undefined };
}
