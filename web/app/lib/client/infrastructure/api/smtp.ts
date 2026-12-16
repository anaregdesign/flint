import { api, RequestError, text } from "./http";

export async function readSMTP(signal: AbortSignal) {
  const data = await api("admin/smtp", signal);
  if (typeof data.overridden !== "boolean" || typeof data.has_password !== "boolean" ||
      typeof data.has_client_cert !== "boolean" ||
      (data.tls_mode !== "starttls" && data.tls_mode !== "implicit") ||
      (data.trust !== "startup" && data.trust !== "system" && data.trust !== "custom") ||
      (data.auth_method !== "plain" && data.auth_method !== "login") ||
      typeof data.port !== "number" || !Number.isInteger(data.port) || data.port < 1 || data.port > 65535 ||
      typeof data.username !== "string" || typeof data.display_name !== "string" ||
      (data.minimum_tls !== "1.2" && data.minimum_tls !== "1.3")) throw new RequestError(502);
  return {
    version: text(data.version), host: text(data.host), port: data.port, from: text(data.from),
    displayName: data.display_name, username: data.username, tls: data.minimum_tls,
    tlsMode: data.tls_mode, trust: data.trust, authMethod: data.auth_method, hasClientCert: data.has_client_cert,
    overridden: data.overridden, hasPassword: data.has_password,
  };
}

export type SMTPSettings = Awaited<ReturnType<typeof readSMTP>>;

type Change = { password_action: "reset" } | {
  password_action: "keep" | "replace" | "clear";
  from: string; display_name: string; host: string; port: number;
  minimum_tls: string; username: string; password: string;
  tls_mode: string; trust: string; auth_method: string; ca_pem?: string;
  client_cert_action: "keep" | "replace" | "clear";
  client_cert_pem?: string; client_key_pem?: string;
};

export async function updateSMTP(signal: AbortSignal, version: string, proof: string, change: Change) {
  await api("admin/smtp", signal, { ...change, version, proof });
}
