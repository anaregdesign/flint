import { replace } from "react-router";
import { ownedClients, updateClient } from "../infrastructure/api/clients";
import { RequestError } from "../infrastructure/api/http";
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
      owner: field(form, "owner"),
      scopes: ["openid", ...form.getAll("scope")], claims: form.getAll("claim"),
      first_party: form.has("firstParty"), approved: true, token_endpoint_auth_method: method, jwks,
    };
  }
  try {
    const proof = await reauthenticate(request.signal);
    const result = await updateClient("admin/clients", request.signal, { action, client_id, version, registration, proof });
    return { ...result, message: "Registration saved." };
  } catch (error) {
    return changeFailure(error);
  }
}

export async function applications(signal: AbortSignal) {
  try {
    return await ownedClients(signal);
  } catch (error) {
    if (error instanceof RequestError && error.status === 401) throw replace("/login");
    throw error;
  }
}

function validCallback(value: string) {
  if (!/^https:\/\/[-A-Za-z0-9.]+(:[0-9]+)?(\/[^?#*\\\s]*)?$/.test(value) || !URL.canParse(value)) return false;
  const { hostname } = new URL(value);
  return hostname !== window.location.hostname && !/^[0-9.]+$/.test(hostname) && new TextEncoder().encode(value).length <= 512;
}

// Never construct a self-service command from an administrator registration.
export async function manageApplication(request: Request): Promise<Result> {
  const form = await request.formData();
  const action = field(form, "action");
  const invalid: Feedback = { error: "Check the selected item and entered values, then try again." };
  let command;
  if (action === "create") {
    const client_name = field(form, "name");
    const callback = field(form, "callback");
    if (!client_name || new TextEncoder().encode(client_name).length > 80 || /[\p{Cc}\p{Bidi_Control}]/u.test(client_name)) {
      return { error: "Use a name of up to 80 UTF-8 bytes without control characters." };
    }
    if (!callback || !validCallback(callback)) return { error: "Enter an HTTPS callback on a different domain without a query or fragment." };
    if (!form.has("control")) return invalid;
    command = { action, registration: { client_name, redirect_uris: [callback] } };
  } else {
    const client_id = field(form, "client_id");
    const version = field(form, "version");
    if (!action || !["disable", "revoke", "rotate"].includes(action) || !client_id || !version) return invalid;
    command = { action, client_id, version };
  }
  try {
    const proof = await reauthenticate(request.signal);
    const result = await updateClient("clients", request.signal, { ...command, proof });
    return { ...result, message: "Registration saved." };
  } catch (error) {
    if (action === "create" && error instanceof RequestError && error.status === 429) {
      return { error: "Registration is limited. Check your application count or contact the administrator." };
    }
    return changeFailure(error);
  }
}
