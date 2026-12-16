import { api, RequestError, text } from "./http";

export async function readSMTP(signal: AbortSignal) {
  const data = await api("admin/smtp", signal);
  if (typeof data.overridden !== "boolean" || typeof data.has_password !== "boolean" ||
      typeof data.port !== "number" || !Number.isInteger(data.port) || data.port < 1 || data.port > 65535 ||
      typeof data.username !== "string" || typeof data.display_name !== "string" ||
      (data.minimum_tls !== "1.2" && data.minimum_tls !== "1.3")) throw new RequestError(502);
  return {
    version: text(data.version), host: text(data.host), port: data.port, from: text(data.from),
    displayName: data.display_name, username: data.username, tls: data.minimum_tls,
    overridden: data.overridden, hasPassword: data.has_password,
  };
}

export type SMTPSettings = Awaited<ReturnType<typeof readSMTP>>;

type Change = { password_action: "reset" } | {
  password_action: "keep" | "replace" | "clear";
  from: string; display_name: string; host: string; port: number;
  minimum_tls: string; username: string; password: string;
};

export async function updateSMTP(signal: AbortSignal, version: string, proof: string, change: Change) {
  await api("admin/smtp", signal, { ...change, version, proof });
}
