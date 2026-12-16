export type MailPurpose = "signup" | "recovery" | "email";
type Purpose = MailPurpose | "bootstrap" | "admin";

// Secrets arrive only in URL fragments. Drop the entire fragment from the
// history entry immediately and keep its contents in memory on this page.
export function readLink(purpose: string | null) {
  const fragment = new URLSearchParams(window.location.hash.slice(1));
  window.history.replaceState(window.history.state, "", window.location.pathname +
    (purpose && window.location.pathname !== "/setup" ? "?" + new URLSearchParams({ purpose }) : ""));
  if (purpose !== "signup" && purpose !== "recovery" && purpose !== "email" &&
      purpose !== "bootstrap" && purpose !== "admin") return null;
  const field = purpose === "bootstrap" || purpose === "admin" ? "grant" : "token";
  const values = fragment.getAll(field);
  if (values.length !== 1 || !values[0]) return null;
  return { purpose: purpose as Purpose, secret: values[0] };
}

// Only the original tab carries the application flow. Email links never carry
// it. Storage can be disabled without preventing enrollment or recovery.
const pending = "flint.pending";
export function rememberFlow(purpose: MailPurpose, flow: string | null) {
  try {
    if (flow) sessionStorage.setItem(pending, JSON.stringify({ purpose, flow }));
    else sessionStorage.removeItem(pending);
  } catch { /* The user can start another sign-in at the application. */ }
}

export function takeFlow(purpose: Purpose): string | null {
  if (purpose !== "signup" && purpose !== "recovery") return null;
  try {
    const data = JSON.parse(sessionStorage.getItem(pending) ?? "null");
    sessionStorage.removeItem(pending);
    return data?.purpose === purpose && typeof data.flow === "string" ? data.flow : null;
  } catch {
    return null;
  }
}

export function callbackTarget(redirect: string): string {
  const target = new URL(redirect, window.location.origin);
  if (target.protocol !== "https:" || target.username || target.password) {
    throw new Error("Invalid redirect");
  }
  return target.href;
}
