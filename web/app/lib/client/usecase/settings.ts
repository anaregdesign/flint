import { replace } from "react-router";
import { getAccount, profileFields, type Profile } from "../infrastructure/api/account";
import { api, RequestError, text } from "../infrastructure/api/http";
import { ceremony } from "./authentication";
import { failure, type Feedback } from "./feedback";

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
  const { signal } = request;
  try {
    const proof = await reauthenticate(signal);
    if (form.get("intent") === "add") {
      await ceremony({ mode: "add", proof }, signal);
      return { message: "Passkey added." };
    }
    await api("passkeys/remove", signal, { id: text(form.get("id")), proof });
    return { message: "Passkey removed." };
  } catch (error) {
    return failure(error, "We couldn’t update your passkeys. Check your other passkeys and try again.");
  }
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

export async function withdraw(request: Request): Promise<Feedback> {
  try {
    const id = text((await request.formData()).get("client_id"));
    await api("withdraw", request.signal, { client_id: id });
    return { message: "Access to your personal details has been withdrawn." };
  } catch (error) {
    return failure(error, "We couldn’t withdraw access. Please try again.");
  }
}
