import { api, list, object, text, RequestError } from "./http";

type Row = Record<string, unknown>;
const optional = (value: unknown) => typeof value === "string" && value || undefined;
const count = (value: unknown) => typeof value === "number" && Number.isSafeInteger(value) && value >= 0 ? value : undefined;

function read(signal: AbortSignal, view: string, filters: Row = {}) {
  return api("admin/read", signal, { view, ...filters });
}

async function page<T>(signal: AbortSignal, view: string, filters: Row, parse: (row: Row) => T) {
  const data = await read(signal, view, filters);
  return { items: list(data.items).map(item => parse(object(item))), cursor: optional(data.cursor) };
}

function person(row: Row) {
  if (row.status !== "active" && row.status !== "suspended") throw new RequestError(502);
  return { id: text(row.id), email: text(row.email), active: row.status === "active", admin: row.admin === true, staff: optional(row.staff) };
}

export function users(signal: AbortSignal, filters: Row) {
  return page(signal, "users", filters, person);
}

export async function user(signal: AbortSignal, account: string) {
  const data = await read(signal, "user", { account });
  if (data.id !== account) throw new RequestError(502);
  return {
    ...person(data), passkeys: list(data.passkeys).map(key => text(object(key).id)),
    sessionCount: count(data.session_count), partial: data.session_count_partial === true,
    recovery: data.recovery_pending === true,
  };
}

export function sessions(signal: AbortSignal, account: string, cursor?: string) {
  return page(signal, "sessions", { account, cursor }, row => ({
    id: text(row.id), authTime: text(row.auth_time), lastActivity: text(row.last_activity),
    expires: text(row.expires), current: row.current === true,
  }));
}

export function consents(signal: AbortSignal, account: string, cursor?: string) {
  return page(signal, "consents", { account, cursor }, row => ({
    clientId: text(row.client_id), claims: list(row.claims).map(text),
  }));
}

export function audit(signal: AbortSignal, filters: Row) {
  return page(signal, "audit", filters, row => ({
    actor: optional(row.actor), target: optional(row.target), action: text(row.action),
    outcome: optional(row.outcome), time: text(row.time),
  }));
}

export function mail(signal: AbortSignal, cursor?: string) {
  return page(signal, "mail", { cursor }, row => ({
    id: text(row.id), purpose: text(row.purpose), attempts: count(row.attempts),
    failed: row.failed === true, retryable: row.retryable === true, deadline: text(row.deadline), next: optional(row.next_attempt),
  }));
}

export async function overview(signal: AbortSignal, cursor?: string) {
  const data = await read(signal, "overview", { cursor });
  return {
    active: count(data.active_users), suspended: count(data.suspended_users),
    sessions: count(data.active_sessions), clients: count(data.clients), enabled: count(data.enabled_clients),
    pending: count(data.mail_pending), failed: count(data.mail_failed), delay: count(data.oldest_due_seconds),
    success: count(data.login_success), failure: count(data.login_failure),
    limited: count(data.rate_limited),
    ready: data.flashlight_ready === true, partial: data.partial === true, cursor: optional(data.cursor),
  };
}

export async function system(signal: AbortSignal) {
  const data = await read(signal, "system");
  return {
    ready: data.flashlight_ready === true,
    smtpObservedAt: optional(data.smtp_observed_at),
    smtp: data.smtp_status === "ok" || data.smtp_status === "failed" ? data.smtp_status : "unknown",
    settings: Object.entries(object(data.settings ?? {})).map(([key, value]) => [key, text(value)] as const),
  };
}

export const changes = ["promote", "demote", "suspend", "reinstate", "delete", "revoke-all", "revoke-session",
  "remove-key", "withdraw", "cancel-recovery", "retry-mail"] as const;
export type Change = typeof changes[number];

export function change(signal: AbortSignal, action: Change, proof: string, account?: string, id?: string) {
  return api("admin/change", signal, { action, proof, account, ...(action === "withdraw" ? { client_id: id } : { id }) });
}

export function delegate(signal: AbortSignal, account: string, id: string | undefined, proof: string) {
  return api("admin/change", signal, { action: "set-staff", account, id, proof });
}
