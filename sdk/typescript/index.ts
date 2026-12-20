// Server-side confidential Web client. Keep pending transactions and sessions
// in the application, keyed by opaque, browser-bound handles.
import * as oidc from "openid-client";
import { createRemoteJWKSet, jwtVerify } from "jose";
import { createHash } from "node:crypto";

export type Principal = Readonly<{ issuer: string; subject: string }>;
export type Session = {
  authorize(write: boolean): Promise<Principal>;
  requireProtection(): Promise<Principal>;
  close(): void;
};
const deny = (): never => { throw new Error("Sign-in required"); };

export async function discover(issuer: string, clientId: string, secret: string, redirectURI: string) {
  const origin = new URL(issuer);
  const callback = new URL(redirectURI);
  if (origin.origin !== issuer || origin.protocol !== "https:" || !clientId || !secret ||
      callback.protocol !== "https:" || callback.href !== redirectURI || callback.search || callback.hash ||
      callback.username || callback.password) throw new Error("Invalid Web client");
  const cfg = await oidc.discovery(origin, clientId, { id_token_signed_response_alg: "RS256" },
    oidc.ClientSecretBasic(secret), { timeout: 5, execute: [oidc.enableNonRepudiationChecks] });
  const server = cfg.serverMetadata();
  for (const [field,path] of Object.entries({ authorization_endpoint: "/authorize", token_endpoint: "/token",
    userinfo_endpoint: "/userinfo", jwks_uri: "/jwks", introspection_endpoint: "/introspect", end_session_endpoint: "/end_session" })) {
    if (server[field] !== issuer + path) throw new Error("Unexpected endpoint");
  }

  const keys = createRemoteJWKSet(new URL(issuer + "/jwks"), { timeoutDuration: 5000 });
  // The receiver must check the kind for this endpoint, then deduplicate by
  // (issuer, id) in the same transaction as the local effect.
  async function verifyEvent(raw: string) {
    if (!raw || raw.length > 16384 || /\s/.test(raw)) return deny();
    try {
      const { protectedHeader: header, payload: p } = await jwtVerify(raw, keys, {
        issuer, audience: clientId, algorithms: ["RS256"], maxTokenAge: 300,
        requiredClaims: ["iat", "sub", "jti", "events"],
      });
      if (!header.kid || Object.keys(header).length !== 3 || !p.sub || !p.jti ||
          p.aud !== clientId || typeof p.iat !== "number" || !Number.isSafeInteger(p.iat) ||
          p.iat <= Math.floor(Date.now()/1000)-300 || "nonce" in p ||
          typeof p.events !== "object" || !p.events || Object.keys(p.events).length !== 1) return deny();
      const [[name, value]] = Object.entries(p.events);
      if (!value || typeof value !== "object" || Array.isArray(value) || Object.keys(value).length) return deny();
      const principal = Object.freeze({ issuer, subject: p.sub });
      const base = { principal, id: p.jti, issuedAt: p.iat };
      if (header.typ === "logout+jwt" && name === "http://schemas.openid.net/event/backchannel-logout"
          && typeof p.exp === "number" && !("toe" in p)) return { ...base, kind: "logout" };
      const prefix = issuer + "/events/";
      const kind = name.slice(prefix.length);
      if (header.typ !== "secevent+jwt" || !name.startsWith(prefix) || "exp" in p ||
          typeof p.toe !== "number" || !Number.isSafeInteger(p.toe) || p.toe <= 0 || p.toe > p.iat ||
          !["session.revoked", "account.deleted", "account.recovered", "account.suspended", "account.reinstated",
            "account.email_changed", "account.deletion_requested", "connection.disconnected", "consent.withdrawn"].includes(kind)) return deny();
      return { ...base, kind, occurredAt: p.toe };
    } catch { return deny(); }
  }

  function session(token: string, subject: string, deadline: number): Session {
    const person = Object.freeze({ issuer, subject });
    let live = true, checked = -Infinity;
    const close = () => { live = false; token = ""; };
    async function authorize(write: boolean) {
      const started = performance.now();
      if (!live || started >= deadline) { close(); return deny(); }
      if (!write && started < checked + 60_000) return person;
      try {
        const info = await oidc.fetchUserInfo(cfg,token,subject);
        if (live && info.sub === subject && performance.now() < Math.min(deadline, started + 60_000)) {
          checked = started;
          return person;
        }
      } catch { /* Refuse access after any failed check. */ }
      close();
      return deny();
    }
    async function requireProtection() {
      await authorize(true);
      const result = await oidc.tokenIntrospection(cfg,token);
      if (!live || performance.now() >= deadline || !result.active || result.iss !== issuer ||
          result.client_id !== clientId || result.sub !== subject || result.recovery_locked !== true) return deny();
      return person;
    }
    return { authorize, requireProtection, close };
  }

  async function start(fresh = false) {
    const state = oidc.randomState(), nonce = oidc.randomNonce(), verifier = oidc.randomPKCECodeVerifier();
    const began = Date.now(), end = performance.now() + 600_000;
    let used = false;
    const url = oidc.buildAuthorizationUrl(cfg, { redirect_uri: redirectURI, response_type:"code", scope:"openid",
      state, nonce, code_challenge_method:"S256", code_challenge: await oidc.calculatePKCECodeChallenge(verifier),
      ...(fresh ? { prompt: "login", max_age: "0" } : {}) });
    async function complete(input: URL): Promise<Session> {
      if (used || performance.now() >= end) return deny();
      used = true;
      const target = new URL(input);
      target.search = "";
      if (target.href !== redirectURI) return deny();
      const sent = performance.now();
      try {
        const result = await oidc.authorizationCodeGrant(cfg, input,
          { expectedState:state, expectedNonce:nonce, pkceCodeVerifier:verifier, idTokenExpected:true });
        const claims = result.claims();
        const digest = createHash("sha256").update(result.access_token).digest().subarray(0,16).toString("base64url");
        if (!claims?.sub || claims.iss !== issuer || claims.aud !== clientId || claims.at_hash !== digest ||
            !Number.isSafeInteger(result.expires_in) || result.token_type.toLowerCase() !== "bearer" ||
            (fresh && (typeof claims.auth_time !== "number" || claims.auth_time < Math.floor(began / 1000) ||
              claims.auth_time > Math.floor(Date.now()/1000)))) return deny();
        const active = session(result.access_token, claims.sub, sent + (result.expires_in! - 1)*1000);
        await active.authorize(true);
        return active;
      } catch { return deny(); }
    }
    return { url, complete };
  }
  function logout(postLogoutRedirectUri: string, state: string) {
    return oidc.buildEndSessionUrl(cfg, { client_id:clientId, post_logout_redirect_uri:postLogoutRedirectUri, state });
  }
  // Initiate from an authenticated, CSRF-protected membership action.
  // persist must atomically reject any conflicting local or Flint identity.
  async function startLink(localID: string) {
    if (!localID) return deny();
    const pending = await start(true);
    let used = false;
    async function complete(input: URL, currentLocalID: string,
        persist: (localID: string, principal: Principal) => Promise<void>) {
      if (used) return deny();
      used = true;
      if (localID !== currentLocalID) return deny();
      const session = await pending.complete(input);
      try { await persist(localID, await session.authorize(true)); }
      finally { session.close(); }
    }
    return { url: pending.url, complete };
  }
  return { start, startLink, logout, verifyEvent };
}

// The application still owns membership, CSRF and resource authorization.
export function protect(lookup: (r: Request) => Promise<Session | undefined>,
    handle: (r: Request, principal: Principal) => Promise<Response>) {
  return async (request: Request) => {
    const session = await lookup(request);
    const user = await session?.authorize(!["GET","HEAD"].includes(request.method)).catch(() => undefined);
    if (!user) return new Response("Sign-in required", { status: 401 });
    return handle(request, user);
  };
}
