import { updateClient } from "../infrastructure/api/clients";
import { profileFields } from "../infrastructure/api/account";
import { field } from "./administration";
import { changeFailure, type Feedback } from "./feedback";
import { reauthenticate } from "./settings";

export const scopes = {
  email: ["email", "email_verified"],
  profile: profileFields,
} as const;

// Reject anything other than public key fields before transmitting a pasted JWKS.
function publicKeys(raw: string) {
  const input: unknown = JSON.parse(raw);
  if (!input || typeof input !== "object" || Object.keys(input).length !== 1 ||
      !("keys" in input) || !Array.isArray(input.keys) || !input.keys.length) return;
  const allowed = ["kty", "kid", "n", "e", "alg", "use"];
  for (const key of input.keys) {
    if (!key || key.kty !== "RSA" || !key.kid || !key.n || !key.e ||
        Object.entries(key).some(([name, value]) => !allowed.includes(name) || typeof value !== "string")) return;
  }
  return input;
}

type Result = Feedback & { id?: string; secret?: string };

export async function saveClient(request: Request): Promise<Result> {
  const form = await request.formData();
  const action = field(form, "action");
  const client_id = field(form, "client_id");
  const version = field(form, "version") ?? "";
  const invalid: Feedback = { error: "Check the selected item and entered values, then try again." };
  if (!action || !["create", "edit", "enable", "disable", "revoke", "rotate"].includes(action) ||
      !client_id || (action !== "create" && !version)) return invalid;

  let registration;
  if (action === "create" || action === "edit") {
    if (!form.has("approved")) return invalid;
    const method = field(form, "method");
    let jwks;
    if (method === "private_key_jwt") {
      try { jwks = publicKeys(field(form, "jwks") ?? ""); } catch { /* Show a safe error below. */ }
      if (!jwks) return { error: "Check the public JWKS. Private key fields are not accepted." };
    }
    registration = {
      client_name: field(form, "name"),
      management_uri: field(form, "management"), support_uri: field(form, "support"),
      events_uri: field(form, "events"), backchannel_logout_uri: field(form, "logout"),
      post_logout_redirect_uris: field(form, "after")?.split(/\r?\n/).map(uri => uri.trim()).filter(Boolean),
      resource_client_id: field(form, "resource"), allow_refresh: form.has("refresh"),
      check_recovery: form.has("recovery"),
      redirect_uris: field(form, "redirects")?.split(/\r?\n/).map(uri => uri.trim()).filter(Boolean),
      sector_owner: field(form, "owner"), sector_identifier_uri: field(form, "manifest"),
      scopes: ["openid", ...form.getAll("scope")], claims: form.getAll("claim"),
      first_party: form.has("firstParty"), approved: true, token_endpoint_auth_method: method, jwks,
    };
  }
  try {
    const proof = await reauthenticate(request.signal);
    const result = await updateClient(request.signal, { action, client_id, version, registration, proof });
    return { ...result, message: "Registration saved." };
  } catch (error) {
    return changeFailure(error);
  }
}
