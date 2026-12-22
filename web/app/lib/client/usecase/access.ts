import { useEffect, useState } from "react";
import { api, list, text } from "../infrastructure/api/http";
import { requestingApp } from "../infrastructure/api/account";
import { callbackTarget } from "../infrastructure/browser/links";
import { checkSupport } from "../infrastructure/browser/passkeys";
import { isPending } from "./feedback";
import { reauthenticate } from "./settings";
import { ceremony, pathWithFlow } from "./authentication";

export function useAccessOptions() {
  const [options, setOptions] = useState<{ invitation?: boolean; issuer: string }>({ issuer: "" });
  useEffect(() => {
    const controller = new AbortController();
    void api("access-options", controller.signal).then(data => {
      setOptions({ invitation: data.invitation_only === true, issuer: data.external_issuer ? text(data.external_issuer) : "" });
    }).catch(() => {
      // The issuer enforces registration policy even if the hint is unavailable.
      if (!controller.signal.aborted) setOptions({ invitation: false, issuer: "" });
    });
    return () => controller.abort();
  }, []);
  return options;
}

export async function accessStatus(signal: AbortSignal) {
  const data = await api("access-status", signal);
  if (!Number.isInteger(data.remaining) || typeof data.linked !== "boolean") return;
  return { linked: data.linked, remaining: Number(data.remaining) };
}

export async function codes(signal: AbortSignal, revoke: boolean) {
  const proof = await reauthenticate(signal);
  const data = await api("recovery-codes", signal, { action: revoke ? "revoke" : "replace", proof });
  return list(data.codes).map(text);
}

export async function invite(signal: AbortSignal, email: string) {
  const proof = await reauthenticate(signal);
  await api("admin/invite", signal, { email, proof });
}

export async function exchangeCode(signal: AbortSignal, email: string, code: string) {
  checkSupport(true);
  return text((await api("recover-by-code", signal, { email, code })).grant);
}

export async function recover(signal: AbortSignal, grant: string, flow: string | null) {
  await ceremony({ mode: "recovery", grant }, signal);
  // A lost RP request cannot undo credential replacement.
  if (flow && !await requestingApp(flow, signal).catch(() => null)) return "restart";
  window.location.replace(pathWithFlow("/login", flow));
}

export async function external(signal: AbortSignal, action: "login" | "link" | "unlink" | "resume", flow?: string) {
  if (action === "resume") {
    const data = await api("resume", signal, { flow });
    window.location.replace(callbackTarget(text(data.redirect)));
    return;
  }
  const proof = action === "login" ? undefined : await reauthenticate(signal);
  if (action === "unlink") {
    await api("external/unlink", signal, { proof });
    window.location.replace("/login");
    return;
  }
  const data = await api("external/begin", signal, { action, flow, proof });
  window.location.assign(callbackTarget(text(data.redirect)));
}

// Never replay a write. Abort network and credential prompts on navigation.
export function useAccessTask() {
  const [state, setState] = useState<"busy" | "pending" | "failed">();
  const busy = state === "busy" || state === "pending";
  const [controller] = useState(() => ({ current: new AbortController() }));
  useEffect(() => () => controller.current.abort(), [controller]);
  async function run(operation: (signal: AbortSignal) => Promise<void>) {
    if (busy) return;
    controller.current = new AbortController();
    setState("busy");
    try {
      await operation(controller.current.signal);
      setState(undefined);
    } catch (error) {
      setState(isPending(error) ? "pending" : "failed");
    }
  }
  return { busy, pending: state === "pending", failed: state === "failed", run };
}
