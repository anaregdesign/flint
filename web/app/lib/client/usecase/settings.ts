import { replace } from "react-router";
import { getAccount, profileFields, sessionPage, type Profile } from "../infrastructure/api/account";
import { api, RequestError, text } from "../infrastructure/api/http";
import { ceremony } from "./authentication";
import { changeFailure, failure, type Feedback } from "./feedback";

export async function account(signal: AbortSignal) {
  try {
    return await getAccount(signal);
  } catch (error) {
    if (error instanceof RequestError && error.status === 401) throw replace("/login");
    throw error;
  }
}

export async function reauthenticate(signal: AbortSignal) {
  return text((await ceremony({ mode: "reauth" }, signal)).proof);
}

export async function changeEmail(request: Request): Promise<Feedback> {
  const email = String((await request.formData()).get("email") ?? "").trim();
  const { signal } = request;
  try {
    const proof = await reauthenticate(signal);
    await api("email", signal, { email, proof });
    return { message: "Check your new inbox. Follow the link to confirm the change." };
  } catch (error) {
    return failure(error, "We couldn’t start the change. Check the address and verify your passkey again.");
  }
}

export async function changeKey(request: Request): Promise<Feedback> {
  const form = await request.formData();
  const action = form.get("action");
  const label = form.get("label");
  if (action === "label-key" && (typeof label !== "string" || [...label.trim()].length > 64)) {
    return { error: "Up to 64 characters. Leave blank to clear." };
  }
  const { signal } = request;
  try {
    const proof = await reauthenticate(signal);
    switch (action) {
      case "add":
        await ceremony({ mode: "add", proof }, signal);
        return { message: "Passkey added." };
      case "remove":
        await api("passkeys/remove", signal, { id: text(form.get("id")), proof });
        return { message: "Passkey removed." };
      case "lost-key":
        await api("security", signal, { action, id: text(form.get("id")), proof });
        break;
      case "label-key":
        await api("security", signal, { action, id: text(form.get("id")), label, proof });
        return { message: "Change saved." };
      case "lock-recovery":
      case "unlock-recovery":
        await api("security", signal, { action, proof });
        return { message: "Change saved." };
      default:
        return { error: "Check the selected item and entered values, then try again." };
    }
  } catch (error) {
    return changeFailure(error);
  }
  throw replace("/login");
}

export async function sessions(signal: AbortSignal, cursor?: string) {
  try {
    return await sessionPage(signal, cursor);
  } catch (error) {
    if (error instanceof RequestError && error.status === 401) throw replace("/login");
    throw error;
  }
}

export async function manageSessions(request: Request) {
  const form = await request.formData();
  const { signal } = request;
  const cursor = form.get("cursor");
  if (typeof cursor === "string") return { page: await sessions(signal, cursor || undefined) };
  const action = form.get("action");
  if (action !== "revoke-all" && action !== "revoke-session") {
    return { feedback: { error: "Check the selected item and entered values, then try again." } satisfies Feedback };
  }
  try {
    const proof = await reauthenticate(signal);
    if (action === "revoke-session") {
      await api("security", signal, { action, id: text(form.get("id")), proof });
      return { feedback: { message: "Session ended." } satisfies Feedback };
    }
    await api("security", signal, { action, proof });
  } catch (error) {
    return { feedback: changeFailure(error) };
  }
  throw replace("/login");
}

export async function saveProfile(request: Request): Promise<Feedback> {
  const form = await request.formData();
  const profile: Profile = {};
  for (const key of profileFields) {
    const value = String(form.get(key) ?? "").trim();
    if (value) profile[key] = value;
  }
  try {
    await api("profile", request.signal, { profile });
    return { message: "Profile saved." };
  } catch (error) {
    return failure(error, "We couldn’t save your profile. Check your details and try again.");
  }
}

export async function manageConnection(request: Request): Promise<Feedback> {
  const form = await request.formData();
  const { signal } = request;
  try {
    const client_id = text(form.get("client_id"));
    if (form.get("action") === "disconnect") {
      const proof = await reauthenticate(signal);
      await api("disconnect", signal, { client_id, proof });
      return { message: "App disconnected." };
    }
    if (form.get("action") === "withdraw-claims") {
      const claims = form.getAll("claim");
      if (!claims.length) return { error: "Check the selected item and entered values, then try again." };
      await api("withdraw-claims", signal, { client_id, claims });
      return { message: "Change saved." };
    }
    if (form.get("action") !== "withdraw") return { error: "Check the selected item and entered values, then try again." };
    await api("withdraw", signal, { client_id });
    return { message: "Access to your personal details has been withdrawn." };
  } catch (error) {
    return changeFailure(error);
  }
}
