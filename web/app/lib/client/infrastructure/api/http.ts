// Keep all requests on the issuer origin. Redirects are explicit OIDC responses,
// never an implicit fetch to another host with a credential in the body.
export class RequestError extends Error {
  constructor(readonly status: number, readonly signupPaused = false) {
    super("Request failed.");
  }
}

export function object(value: unknown): Record<string, unknown> {
  if (!value || typeof value !== "object" || Array.isArray(value)) throw new RequestError(502);
  return value as Record<string, unknown>;
}

export function text(value: unknown): string {
  if (typeof value !== "string" || value.length === 0) throw new RequestError(502);
  return value;
}

export function list(value: unknown): unknown[] {
  if (value == null) return [];
  if (!Array.isArray(value)) throw new RequestError(502);
  return value;
}

export async function api(path: string, signal: AbortSignal, body?: object) {
  // Under no-referrer WebKit sends Origin: null for a same-origin mode POST.
  // Pin the destination to this issuer and use Fetch's CORS mode to send Origin.
  const response = await fetch(`${window.location.origin}/api/${path}`, {
    signal,
    method: body ? "POST" : "GET",
    mode: body ? "cors" : "same-origin",
    credentials: "same-origin",
    cache: "no-store",
    redirect: "error",
    headers: body ? { "Content-Type": "application/json", "Idempotency-Key": crypto.randomUUID() } : undefined,
    body: body && JSON.stringify(body),
  });
  if (!response.ok) {
    const paused = path === "signup" && response.status === 503 &&
      (await response.json().catch(() => null))?.error === "signup_paused";
    throw new RequestError(response.status, paused);
  }
  // Acceptance alone cannot confirm a change or provide a login result.
  if (response.status === 202 && path !== "signup" && path !== "recovery") {
    throw new RequestError(202);
  }
  if (response.status === 204) return {};
  return object(await response.json());
}
