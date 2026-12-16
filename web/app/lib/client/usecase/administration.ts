import { replace } from "react-router";
import * as service from "../infrastructure/api/administration";
import { RequestError } from "../infrastructure/api/http";
import { account, reauthenticate } from "./settings";
import { failure, type Feedback } from "./feedback";

export async function administrator(signal: AbortSignal) {
  const actor = await account(signal);
  if (!actor.admin) throw new Response(null, { status: 403 });
  return { id: actor.id };
}

export async function readAdmin<T>(result: Promise<T>) {
  try {
    return await result;
  } catch (error) {
    if (error instanceof RequestError) {
      if (error.status === 401) throw replace("/login");
      throw new Response(null, { status: error.status });
    }
    throw error;
  }
}

export function changeFailure(error: unknown): Feedback {
  if (error instanceof RequestError) {
    switch (error.status) {
      case 401: throw replace("/login");
      case 403: return { error: "This operation isn’t allowed for the current account." };
      case 400: return { error: "Check the selected item and entered values, then try again." };
      case 409: return { error: "This change conflicts with the current state. Refresh the page before trying again." };
    }
    // The server may have committed before the client lost the response.
    if (error.status >= 500) return { error: "We couldn’t confirm this change. Check the current state before trying again." };
  }
  return failure(error, "We couldn’t confirm this change. Check the current state before trying again.");
}

export function field(form: FormData | undefined, key: string) {
  return String(form?.get(key) ?? "").trim() || undefined;
}

export async function change(signal: AbortSignal, form: FormData, account?: string): Promise<Feedback> {
  const action = service.changes.find(change => change === field(form, "action"));
  if (!action || (action === "retry-mail" ? !!account : !account) ||
      (action === "delete" && field(form, "confirm") !== account)) {
    return { error: "Check the selected item and entered values, then try again." };
  }
  try {
    const proof = await reauthenticate(signal);
    await service.change(signal, action, proof, account, field(form, "id"));
  } catch (error) {
    return changeFailure(error);
  }
  if (action === "delete") throw replace("/admin/users");
  return { message: "Change saved." };
}

export async function dashboard(signal: AbortSignal, cursor?: string) {
  // The server returns cumulative totals. Limit work per interaction.
  let totals = await readAdmin(service.overview(signal, cursor));
  for (let i = 1; i < 4 && totals.cursor; i++) {
    totals = await readAdmin(service.overview(signal, totals.cursor));
  }
  return totals;
}

export async function directory(signal: AbortSignal, administrators: boolean, form?: FormData) {
  const search = field(form, "q");
  const role = field(form, "role");
  const status = field(form, "status");
  const cursor = field(form, "cursor");
  const filters = {
    ...(search?.includes("@") ? { email: search } : { account: search }),
    status, admin: administrators ? true : role ? role === "admin" : undefined, cursor,
  };
  const result = await readAdmin(service.users(signal, filters));
  return { ...result, filters: { q: search, status, role }, first: !cursor };
}

export async function events(signal: AbortSignal, form?: FormData) {
  const cursor = field(form, "cursor");
  const filters = { actor: field(form, "actor"), target: field(form, "target"), action: field(form, "action") };
  const result = await readAdmin(service.audit(signal, { ...filters, cursor }));
  return { ...result, filters, first: !cursor };
}

export async function details(signal: AbortSignal, id: string) {
  const [user, sessions, consents] = await readAdmin(Promise.all([
    service.user(signal, id), service.sessions(signal, id), service.consents(signal, id),
  ]));
  return { user, sessions, consents };
}

export async function manage(request: Request, account: string) {
  const form = await request.formData();
  const cursor = field(form, "cursor");
  switch (field(form, "page")) {
    case "sessions": return { sessions: await readAdmin(service.sessions(request.signal, account, cursor)) };
    case "consents": return { consents: await readAdmin(service.consents(request.signal, account, cursor)) };
    default: return { feedback: await change(request.signal, form, account) };
  }
}
