import { updateSMTP } from "../infrastructure/api/smtp";
import { text } from "../infrastructure/api/http";
import { changeFailure, field } from "./administration";
import { normalizeDisplayName } from "./appearance";
import type { Feedback } from "./feedback";
import { reauthenticate } from "./settings";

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
      if (action !== "keep" && action !== "replace" && action !== "clear") {
        return { error: "Check the selected item and entered values, then try again." };
      }
      const change = {
        password_action: action, display_name, from: text(field(form, "from")), host: text(field(form, "host")),
        port: Number(field(form, "port")), minimum_tls: text(field(form, "minimum_tls")),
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
