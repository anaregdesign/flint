import { updateSMTP } from "../infrastructure/api/smtp";
import { RequestError, text } from "../infrastructure/api/http";
import { field } from "./administration";
import { changeFailure, type Feedback } from "./feedback";
import { normalizeDisplayName } from "./appearance";
import { reauthenticate } from "./settings";

export const maxPEMBytes = 32 * 1024;

async function readPEM(form: FormData, name: string) {
  const file = form.get(name);
  if (!(file instanceof File) || !file.size || file.size > maxPEMBytes) throw new RequestError(400);
  return file.text();
}

function validAction(action: string | undefined) {
  return action === "keep" || action === "replace" || action === "clear";
}

export async function saveSMTP(request: Request): Promise<Feedback> {
  const form = await request.formData();
  const { signal } = request;
  try {
    const version = text(form.get("version"));
    const action = field(form, "password_action");
    if (action === "reset") {
      await updateSMTP(signal, version, await reauthenticate(signal), { password_action: action });
    } else {
      const name = String(form.get("display_name") ?? "");
      const display_name = normalizeDisplayName(name);
      if (name && !display_name) return { error: "Enter a visible name of up to 64 characters." };
      const client = field(form, "client_cert_action");
      if (!validAction(action) || !validAction(client)) {
        return { error: "Check the selected item and entered values, then try again." };
      }
      const trust = text(field(form, "trust"));
      const change = {
        password_action: action, display_name, from: text(field(form, "from")), host: text(field(form, "host")),
        port: Number(field(form, "port")), minimum_tls: text(field(form, "minimum_tls")),
        tls_mode: text(field(form, "tls_mode")), trust,
        ...(trust === "custom" && { ca_pem: form.has("keep_ca") ? "" : await readPEM(form, "ca_pem") }),
        client_cert_action: client,
        ...(client === "replace" && {
          client_cert_pem: await readPEM(form, "client_cert_pem"),
          client_key_pem: await readPEM(form, "client_key_pem"),
        }),
        auth_method: action === "clear" ? "plain" : text(field(form, "auth_method")),
        username: action === "clear" ? "" : text(field(form, "username")),
        password: action === "replace" ? text(form.get("password")) : "",
      } as const;
      await updateSMTP(signal, version, await reauthenticate(signal), change);
    }
    return { message: "Change saved." };
  } catch (err) {
    return changeFailure(err);
  }
}
