import { redirectDocument, replace } from "react-router";
import { api, object, RequestError, text } from "../infrastructure/api/http";
import { requestingApp } from "../infrastructure/api/account";
import { checkSupport, passkey } from "../infrastructure/browser/passkeys";
import { initialProfile } from "../infrastructure/browser/initialProfile";
import { callbackTarget, rememberFlow, takeFlow } from "../infrastructure/browser/links";
import { failure, type Feedback } from "./feedback";

type Ceremony =
  | { mode: "signup" | "recovery"; grant: string }
  | { mode: "login" | "reauth" }
  | { mode: "add"; proof: string };

export async function ceremony(input: Ceremony, signal: AbortSignal) {
  const enroll = input.mode !== "login" && input.mode !== "reauth";
  checkSupport(enroll);
  const begin = await api("passkeys/begin", signal, input);
  const challenge = text(begin.challenge);
  const credential = await passkey(enroll, object(begin.publicKey), signal);
  return api("passkeys/finish", signal, {
    challenge, credential, initial_profile: input.mode === "signup" ? initialProfile() : undefined,
  });
}

export function pathWithFlow(path: string, flow: string | null) {
  return flow ? path + "?" + new URLSearchParams({ flow }) : path;
}

// Only the issuer may supply a callback. Never derive it from browser input.
async function continueAtApp(flow: string, signal: AbortSignal, allow?: boolean, claims?: FormDataEntryValue[]) {
  const data = allow === undefined
    ? await api("resume", signal, { flow })
    : await api("consent", signal, { flow, allow, claims });
  return redirectDocument(callbackTarget(text(data.redirect)));
}

export const restart = "This sign-in request could not be completed. Return to the app and start again.";

export async function appContext({ url, request }: { url: URL; request: Request }) {
  const flows = url.searchParams.getAll("flow");
  if (!flows.length) return null;
  if (flows.length !== 1 || !flows[0]) return { error: restart } as const;
  try {
    return await requestingApp(flows[0], request.signal);
  } catch (error) {
    return { error: error instanceof RequestError && error.status === 400
      ? restart : "This service is temporarily unavailable. Please try again later." } as const;
  }
}

export async function consent(request: Request, flow: string | null) {
  const form = await request.formData();
  const answer = form.get("answer");
  if (!flow || (answer !== "allow" && answer !== "deny")) return { error: restart } satisfies Feedback;
  try {
    const choice = form.getAll("claim");
    const partial = answer === "allow" && choice.length !== form.getAll("requested").length;
    return await continueAtApp(flow, request.signal, answer === "allow", partial ? choice : undefined);
  } catch (error) {
    return failure(error, restart);
  }
}

export async function signIn(request: Request, flow: string | null) {
  const { signal } = request;
  try {
    await ceremony({ mode: "login" }, signal);
  } catch (error) {
    return failure(error, "We couldn’t sign you in. Try another passkey or recover your account.");
  }
  rememberFlow("signup", null);
  if (!flow) return replace("/account");
  try {
    return await continueAtApp(flow, signal);
  } catch (error) {
    return failure(error, restart);
  }
}

export async function sendLink(request: Request, purpose: "signup" | "recovery", flow: string | null) {
  const email = String((await request.formData()).get("email") ?? "").trim();
  try {
    await api(purpose, request.signal, { email });
    rememberFlow(purpose, flow);
    return { sent: true, email };
  } catch (error) {
    if (error instanceof RequestError && error.signupPaused) {
      return { error: "New signups are paused. You can still sign in or recover your account.", email } as const;
    }
    return { ...failure(error, "We couldn’t send a link. Check your address and try again."), email };
  }
}

type Verification = Feedback & { grant?: string; complete?: boolean; flow?: string | null; restart?: boolean };

export async function verify(request: Request): Promise<Verification> {
  const form = await request.formData();
  const purpose = form.get("purpose");
  const signal = request.signal;
  const token = form.get("token");
  if (token) {
    try {
      if (purpose !== "email") checkSupport(true);
      const data = await api("verify", signal, { token, purpose });
      if (purpose === "email") return { complete: true };
      return { grant: text(data.grant) };
    } catch (error) {
      return failure(error, "This link is invalid, expired or already used. Request a new link to continue.");
    }
  }
  try {
    const recovering = purpose === "recovery" || purpose === "admin";
    await ceremony({
      mode: recovering ? "recovery" : "signup",
      grant: text(form.get("grant")),
    }, signal);
    const flow = purpose === "recovery" || purpose === "signup" ? takeFlow(purpose) : null;
    // A failed continuation cannot undo the successful enrollment.
    if (flow && !await requestingApp(flow, signal).catch(() => null)) return { complete: true, restart: true };
    return { complete: true, flow };
  } catch (error) {
    return failure(error, "We couldn’t save this passkey. Try again or request a new link.");
  }
}

export async function signOut(signal: AbortSignal): Promise<Feedback> {
  try {
    await api("logout", signal, {});
    rememberFlow("signup", null);
    return { message: "You’ve signed out of {service}." };
  } catch (error) {
    return failure(error, "We couldn’t sign you out. Try again before leaving this device.");
  }
}
