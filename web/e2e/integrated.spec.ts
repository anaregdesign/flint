import { test, expect, type APIRequestContext, type Page } from "@playwright/test";
import { createHash, createPublicKey, randomBytes, verify } from "node:crypto";

async function authenticator(page: Page) {
  const cdp = await page.context().newCDPSession(page);
  await cdp.send("WebAuthn.enable");
  const { authenticatorId } = await cdp.send("WebAuthn.addVirtualAuthenticator", {
    options: {
      protocol: "ctap2", transport: "internal", hasResidentKey: true,
      hasUserVerification: true, isUserVerified: true, automaticPresenceSimulation: true,
    },
  });
  return {
    clear: () => cdp.send("WebAuthn.clearCredentials", { authenticatorId }),
    keys: async () => (await cdp.send("WebAuthn.getCredentials", { authenticatorId })).credentials,
  };
}

// A test-only mailbox exposed by the in-memory Go fixture. No real mail is sent.
async function openMail(page: Page, purpose: "signup" | "recovery" | "email") {
  let token = "";
  await expect.poll(async () => {
    const response = await page.request.get("/__mail/" + purpose);
    if (response.ok()) token = (await response.json()).token;
    return !!token;
  }, { timeout: 15_000 }).toBeTruthy();
  await page.goto(`/verify-email?purpose=${purpose}#token=${token}`);
  await expect(page).toHaveURL(`/verify-email?purpose=${purpose}`);
}

// The test process is the confidential app. Browser code never receives the
// client secret, PKCE verifier, ID token or access token.
const callback = "https://journal.localhost:48572/callback";

async function startAuthorization(page: Page, scope: string, prompt: string) {
  const state = randomBytes(24).toString("base64url");
  const nonce = randomBytes(24).toString("base64url");
  const verifier = randomBytes(32).toString("base64url");
  const query = new URLSearchParams({
    client_id: "journal", response_type: "code", redirect_uri: callback, scope, state, nonce, prompt,
    code_challenge: createHash("sha256").update(verifier).digest("base64url"),
    code_challenge_method: "S256",
  });
  await page.goto("/authorize?" + query);
  return { state, nonce, verifier };
}

async function redeem(page: Page, request: APIRequestContext, flow: Awaited<ReturnType<typeof startAuthorization>>) {
  await page.waitForURL(callback + "?**");
  const params = new URL(page.url()).searchParams;
  expect(params.get("state")).toBe(flow.state);
  const code = params.get("code");
  if (!code) throw new Error("Missing authorization code");
  const response = await request.post("/token", {
    headers: { Authorization: "Basic " + Buffer.from("journal:browser-fixture").toString("base64") },
    form: { grant_type: "authorization_code", code, redirect_uri: callback, code_verifier: flow.verifier },
  });
  expect(response.status()).toBe(200);
  const tokens = await response.json();
  const [header, payload, signature] = tokens.id_token.split(".");
  const { keys } = await (await request.get("/jwks")).json();
  const key = createPublicKey({ key: keys[0], format: "jwk" });
  expect(JSON.parse(Buffer.from(header, "base64url").toString())).toMatchObject({ alg: "RS256", kid: keys[0].kid });
  expect(verify("RSA-SHA256", Buffer.from(header + "." + payload), key, Buffer.from(signature, "base64url"))).toBe(true);
  const claims = JSON.parse(Buffer.from(payload, "base64url").toString());
  expect(claims).toMatchObject({ iss: new URL(response.url()).origin, aud: "journal", nonce: flow.nonce });
  expect(claims.exp).toBeGreaterThan(Date.now() / 1000);
  expect(claims.email).toBeUndefined();
  expect(claims.sub).toBeTruthy();
  const info = () => request.get("/userinfo", { headers: { Authorization: "Bearer " + tokens.access_token } });
  return { sub: claims.sub, info };
}

test("WebAuthn, OIDC consent, account edits, recovery, SSO and logout", async ({ page, request }) => {
  test.setTimeout(90_000);
  const csp: string[] = [];
  page.on("console", (message) => {
    if (/content security policy/i.test(message.text())) csp.push(message.text());
  });
  const device = await authenticator(page);
  const click = (name: string) => page.getByRole("button", { name, exact: true }).click();
  const follow = (name: string) => page.getByRole("link", { name, exact: true }).click();
  const suffix = randomBytes(8).toString("hex");
  const address = `city-${suffix}@example.net`;
  const updated = `lights-${suffix}@example.net`;
  const authorization = await startAuthorization(page, "openid email profile", "login consent");
  await follow("Create an account");
  await page.getByLabel("Email address").fill(address);
  await click("Send confirmation link");
  await expect(page.getByRole("heading", { name: "Check your inbox" })).toBeVisible();
  await openMail(page, "signup");
  await click("Confirm email");
  await click("Create passkey");
  await follow("Continue to sign in");
  const first = (await device.keys())[0];
  expect(first.isResidentCredential).toBe(true);
  await click("Sign in with a passkey");
  await expect(page.getByRole("heading")).toContainText("Field notes");
  await expect(page.getByText(address)).toBeVisible();
  await click("Allow and continue");
  const grant = await redeem(page, request, authorization);
  await expect((await grant.info()).json()).resolves.toEqual({ sub: grant.sub, email: address });
  await page.goto("/account");
  await expect(page.getByText(address)).toBeVisible();

  await follow("Passkeys");
  await expect(page.getByRole("button", { name: "Remove passkey 1" })).toHaveCount(0);
  // Simulate choosing a second device only after verifying with the first.
  // The request and challenge still go to the real server unchanged.
  await page.route("**/api/passkeys/begin", async (route) => {
    if (route.request().postDataJSON().mode === "add") await device.clear();
    await route.continue();
  });
  await click("Add passkey");
  await expect(page.getByRole("status")).toHaveText("Passkey added.");
  await click("Remove passkey 1");
  await click("Verify and remove");
  await expect(page.getByRole("status")).toHaveText("Passkey removed.");
  await expect(page.getByRole("button", { name: "Remove passkey 1" })).toHaveCount(0);

  await follow("Profile");
  await page.getByLabel("Nickname").fill("Mika");
  await click("Save profile");
  await expect(page.getByRole("status")).toHaveText("Profile saved.");
  await page.reload();
  await expect(page.getByLabel("Nickname")).toHaveValue("Mika");
  await expect((await grant.info()).json()).resolves.toEqual({ sub: grant.sub, email: address, nickname: "Mika" });

  await follow("Apps");
  await click("Withdraw access");
  await expect(page.getByText(/haven’t shared/)).toBeVisible();
  await expect((await grant.info()).json()).resolves.toEqual({ sub: grant.sub });

  await follow("Account");
  await page.getByLabel("New email address").fill(updated);
  await click("Verify and send link");
  await expect(page.getByRole("status")).toContainText("Check your new inbox");
  await openMail(page, "email");
  await click("Confirm new email");
  await follow("View account");
  await expect(page.getByText(updated)).toBeVisible();

  await device.clear();
  await page.goto("/recovery");
  await page.getByLabel("Email address").fill(updated);
  await click("Send recovery link");
  await expect(page.getByRole("heading", { name: "Check your inbox" })).toBeVisible();
  await openMail(page, "recovery");
  await click("Continue recovery");
  await click("Create passkey");
  await expect(page.getByRole("heading", { name: "Passkey replaced" })).toBeVisible();
  expect((await device.keys())[0].credentialId).not.toBe(first.credentialId);
  expect((await page.request.get("/api/account")).status()).toBe(401);
  expect((await grant.info()).status()).toBe(401);
  await follow("Continue to sign in");
  await click("Sign in with a passkey");
  await expect(page.getByText(updated)).toBeVisible();
  await follow("Profile");
  await expect(page.getByLabel("Nickname")).toHaveValue("Mika");
  const silent = await startAuthorization(page, "openid", "none");
  const next = await redeem(page, request, silent);
  expect(next.sub).toBe(grant.sub);
  await expect((await next.info()).json()).resolves.toEqual({ sub: grant.sub });
  await page.goto("/account");
  await follow("Sign out");
  await click("Sign out");
  await expect(page.getByRole("status")).toContainText("signed out");
  await page.goto("/account");
  await expect(page).toHaveURL("/login");
  expect(csp).toEqual([]);
});
