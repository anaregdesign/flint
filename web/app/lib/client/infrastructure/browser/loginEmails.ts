// These are local suggestions, never evidence of identity. A browser may block
// storage entirely, even when a passkey and session cookie work.
const key = "flint.loginEmails";
const limit = 5;

function isAddress(value: unknown): value is string {
  return typeof value === "string" && value.length <= 254 &&
    /^[^\s@\p{Cc}\p{Bidi_Control}<>]+@[a-zA-Z0-9.-]+$/u.test(value);
}

export function loginEmails(): string[] {
  try {
    const raw = localStorage.getItem(key);
    if (!raw || raw.length > 8192) return [];
    const list: unknown = JSON.parse(raw);
    if (Array.isArray(list)) return [...new Set(list.filter(isAddress))].slice(0, limit);
  } catch { /* Storage is optional. */ }
  return [];
}

export function rememberLoginEmail(email: unknown) {
  if (!isAddress(email)) return;
  try {
    const next = [email, ...loginEmails().filter(item => item !== email)];
    localStorage.setItem(key, JSON.stringify(next.slice(0, limit)));
  } catch { /* A confirmed sign-in can continue without a saved suggestion. */ }
}

export function forgetLoginEmail(email: string) {
  try {
    const next = loginEmails().filter(item => item !== email);
    if (next.length) localStorage.setItem(key, JSON.stringify(next));
    else localStorage.removeItem(key);
    return next;
  } catch {
    return undefined;
  }
}
