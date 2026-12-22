import { test, expect, type APIRequestContext, type Page } from "@playwright/test";
import { readFile } from "node:fs/promises";
import { execFileSync } from "node:child_process";
import { createHash, createPublicKey, randomBytes, verify } from "node:crypto";

// Generate short-lived test material in memory. No private key fixture on disk.
function smtpCertificate(ca: boolean) {
  const pem = execFileSync("openssl", [
    "req", "-x509", "-newkey", "ec", "-pkeyopt", "ec_paramgen_curve:prime256v1", "-nodes", "-days", "1",
    "-config", "/dev/null", "-subj", "/CN=SMTP fixture", "-addext", "basicConstraints=critical,CA:" + (ca ? "TRUE" : "FALSE"),
    "-addext", ca ? "keyUsage=critical,keyCertSign" : "extendedKeyUsage=clientAuth",
  ], { stdio: ["ignore", "pipe", "pipe"] });
  const start = pem.indexOf("-----BEGIN CERTIFICATE-----");
  expect(start).toBeGreaterThan(0);
  return { cert: pem.subarray(start), key: pem.subarray(0, start) };
}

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
    bogusSignature: (isBogusSignature: boolean) =>
      cdp.send("WebAuthn.setResponseOverrideBits", { authenticatorId, isBogusSignature }),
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

// The test process acts as each confidential app during the OIDC exchange.
const journal = { id: "journal", callback: "https://journal.localhost:48572/callback" };

async function startAuthorization(page: Page, scope: string, prompt: string, app = journal) {
  const state = randomBytes(24).toString("base64url");
  const nonce = randomBytes(24).toString("base64url");
  const verifier = randomBytes(32).toString("base64url");
  const query = new URLSearchParams({
    client_id: app.id, response_type: "code", redirect_uri: app.callback, scope, state, nonce, prompt,
    code_challenge: createHash("sha256").update(verifier).digest("base64url"),
    code_challenge_method: "S256",
  });
  await page.goto("/authorize?" + query);
  return { state, nonce, verifier, app };
}

async function redeem(page: Page, request: APIRequestContext, flow: Awaited<ReturnType<typeof startAuthorization>>,
  secret = "browser-fixture") {
  const { id, callback } = flow.app;
  await page.waitForURL(callback + "?**");
  const params = new URL(page.url()).searchParams;
  expect(params.get("state")).toBe(flow.state);
  const code = params.get("code");
  if (!code) throw new Error("Missing authorization code");
  const response = await request.post("/token", {
    headers: { Authorization: "Basic " + Buffer.from(id + ":" + secret).toString("base64") },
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
  expect(claims).toMatchObject({ iss: new URL(response.url()).origin, aud: id, nonce: flow.nonce });
  expect(claims.exp).toBeGreaterThan(Date.now() / 1000);
  expect(claims.email).toBeUndefined();
  expect(claims.sub).toBeTruthy();
  const info = () => request.get("/userinfo", { headers: { Authorization: "Bearer " + tokens.access_token } });
  return { sub: claims.sub, info };
}

test("setup sends the issuer Origin without a Referer", { tag: "@issuer-origin" }, async ({ page, baseURL }) => {
  // Only the HTTP exchange is under test. Some Linux WebKit builds have no WebAuthn provider.
  await page.addInitScript(() => {
    Object.defineProperty(navigator, "credentials", { value: { create: async () => null } });
    if (!window.PublicKeyCredential?.parseCreationOptionsFromJSON) {
      Object.defineProperty(window, "PublicKeyCredential", {
        value: class {
          static parseCreationOptionsFromJSON(options: unknown) { return options; }
          static parseRequestOptionsFromJSON() { throw new Error("Unexpected assertion"); }
          toJSON() { throw new Error("Unexpected credential"); }
        },
      });
    }
  });
  const setup = await page.request.get("/__setup");
  expect(setup.status()).toBe(200);
  const { grant } = await setup.json();
  await page.goto("/setup#grant=" + grant);
  await expect(page).toHaveURL("/setup");
  const begin = page.waitForResponse("**/api/passkeys/begin");
  await page.getByRole("button", { name: "Create passkey" }).click();
  const response = await begin;
  expect(response.status()).toBe(200);
  expect(await response.request().headerValue("origin")).toBe(baseURL);
  expect(await response.request().headerValue("referer")).toBeNull();
});

test("access options issue offline codes once and replace a missing passkey", async ({ page }) => {
  test.setTimeout(45_000);
  const device = await authenticator(page);
  const email = `offline-${randomBytes(8).toString("hex")}@example.org`;
  const click = (name: string) => page.getByRole("button", { name, exact: true }).click();
  await page.goto("/signup");
  await page.getByLabel("Email address").fill(email);
  await click("Send confirmation link");
  await expect(page.getByRole("heading", { name: "Check your inbox" })).toBeVisible();
  await openMail(page, "signup");
  await click("Confirm email");
  await click("Create passkey");
  await page.getByRole("link", { name: "Continue to sign in" }).click();
  await click("Sign in with a passkey");
  await page.getByRole("link", { name: "Passkeys", exact: true }).click();
  await click("Generate new codes");
  const displayed = page.locator("section").filter({ hasText: "Recovery codes" }).locator("code");
  await expect(displayed).toHaveCount(8);
  const code = await displayed.first().innerText();
  await click("I’ve saved my codes");
  await expect(displayed).toHaveCount(0);
  await page.reload();
  await expect(page.getByText(/Unused codes/)).toContainText("8");
  await expect(displayed).toHaveCount(0);
  await page.context().clearCookies();
  await device.clear();
  await page.goto("/recovery");
  await page.locator("summary").filter({ hasText: "Use a recovery code" }).click();
  await page.locator("input[name=address]").fill(email);
  await page.locator("input[name=code]").fill(code);
  await click("Use a recovery code");
  await click("Create passkey");
  await expect(page).toHaveURL("/login");
  await click("Sign in with a passkey");
  await page.getByRole("link", { name: "Passkeys", exact: true }).click();
  await expect(page.getByText(/Unused codes/)).toContainText("0");
});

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
  await expect(page.getByText("Field notes", { exact: true })).toBeVisible();
  // A second user agent cannot reuse the address bar's flow handle.
  const flowID = new URL(page.url()).searchParams.get("flow");
  expect((await request.get("/api/flow?flow=" + flowID)).status()).toBe(400);
  await follow("Create an account");
  await expect(page.getByText("Field notes", { exact: true })).toBeVisible();
  await expect(page.getByRole("heading", { name: "Create an account", exact: true })).toBeVisible();
  await page.getByLabel("Email address", { exact: true }).fill(address);
  await click("Send confirmation link");
  await expect(page.getByRole("heading", { name: "Check your inbox" })).toBeVisible();
  await openMail(page, "signup");
  await click("Confirm email");
  // The enrollment browser can have a different language than the UI and
  // than the browser that requested the email.
  const zone = await page.evaluate(() => {
    Object.defineProperty(navigator, "languages", { value: ["bad_locale", "de-de", "fr"] });
    return new Intl.DateTimeFormat().resolvedOptions().timeZone;
  });
  await click("Create passkey");
  await follow("Continue to sign in");
  const first = (await device.keys())[0];
  expect(first.isResidentCredential).toBe(true);
  const login = page.waitForRequest("**/api/passkeys/begin");
  await click("Sign in with a passkey");
  expect((await login).postDataJSON()).toEqual({ mode: "login" });
  await expect(page.getByRole("heading")).toContainText("Field notes");
  expect(await page.evaluate(() => localStorage.getItem("flint.loginEmails"))).toBeNull();
  await expect(page.getByText(address)).toBeVisible();
  await click("Allow and continue");
  const grant = await redeem(page, request, authorization);
  await expect((await grant.info()).json()).resolves.toEqual({ sub: grant.sub, email: address });
  await page.goto("/account");
  await expect(page.getByText(address)).toBeVisible();

  await follow("Passkeys");
  await expect(page.getByRole("button", { name: "Remove passkey 1" })).toHaveCount(0);
  await expect(page.locator("article time")).toHaveCount(1);
  await page.locator("article summary").click();
  await page.getByLabel("Private label").fill("Work key");
  await click("Verify and save");
  await expect(page.getByText("Work key", { exact: true })).toBeVisible();
  // Simulate choosing a second device only after verifying with the first.
  // The request and challenge still go to the real server unchanged.
  await page.route("**/api/passkeys/begin", async (route) => {
    if (route.request().postDataJSON().mode === "add") await device.clear();
    await route.continue();
  });
  await click("Add passkey");
  await expect(page.getByRole("status")).toHaveText("Passkey added.");
  await expect(page.getByText("Work key", { exact: true })).toBeVisible();
  for (const [current, after] of [["off", "on"], ["on", "off"]]) {
    await click(`Turn ${current} email recovery`);
    await click("Verify and continue");
    await expect(page.getByRole("button", { name: `Turn ${after} email recovery` })).toBeVisible();
    expect((await (await page.request.get("/api/account")).json()).recovery_locked).toBe(current === "off");
  }
  await click("Remove passkey 1");
  await click("Verify and remove");
  await expect(page.getByRole("status")).toHaveText("Passkey removed.");
  await expect(page.getByRole("button", { name: "Remove passkey 1" })).toHaveCount(0);

  await follow("Profile");
  const icon = page.getByRole("img", { name: "Default profile icon" });
  const avatar = await icon.evaluate(node => node.outerHTML);
  const image = await page.evaluate(() => {
    const tile = document.createElement("canvas");
    tile.width = tile.height = 64;
    return tile.toDataURL().split(",")[1];
  });
  await page.getByLabel("Upload profile icon").setInputFiles({
    name: "icon.png", mimeType: "image/png", buffer: Buffer.from(image, "base64"),
  });
  await expect(page.getByRole("img", { name: "Upload profile icon" })).toBeVisible();
  expect((await page.request.get("/api/avatar")).headers()["content-type"]).toBe("image/png");
  await click("Remove uploaded icon");
  await expect(page.getByRole("img", { name: "Upload profile icon" })).toHaveCount(0);
  expect((await page.request.get("/api/avatar")).status()).toBe(404);
  const locale = page.getByRole("combobox", { name: "Language tag" });
  const timeZone = page.getByRole("combobox", { name: "Time zone" });
  await expect(locale).toHaveValue("de-DE");
  await expect(timeZone).toHaveValue(zone);
  await locale.fill("");
  await timeZone.fill("");
  await page.getByLabel("Nickname").fill("Mika");
  await click("Save profile");
  await expect(page.getByRole("status")).toHaveText("Profile saved.");
  await page.reload();
  await expect(page.getByLabel("Nickname")).toHaveValue("Mika");
  await expect((await grant.info()).json()).resolves.toEqual({ sub: grant.sub, email: address, nickname: "Mika" });

  await follow("Apps");
  await click("Withdraw access");
  await expect(page.getByText("Account identifier only")).toBeVisible();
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
  await page.getByLabel("Email address", { exact: true }).fill(updated);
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
  await expect(locale).toHaveValue("");
  await expect(timeZone).toHaveValue("");
  expect(await icon.evaluate(node => node.outerHTML)).toBe(avatar);
  const silent = await startAuthorization(page, "openid", "none");
  const next = await redeem(page, request, silent);
  expect(next.sub).toBe(grant.sub);
  await expect((await next.info()).json()).resolves.toEqual({ sub: grant.sub });

  await page.goto("/account/apps");
  await expect(page.getByText("Account identifier only")).toBeVisible();
  await click("Disconnect");
  await expect(page.getByRole("dialog")).toContainText("Field notes");
  await click("Verify and continue");
  await expect(page.getByText("No connected apps.")).toBeVisible();
  expect((await next.info()).status()).toBe(401);
  await startAuthorization(page, "openid", "none");
  expect(new URL(page.url()).searchParams.get("error")).toEqual("consent_required");
  const reconnect = await startAuthorization(page, "openid", "login");
  await click("Sign in with a passkey");
  await expect(page.getByText(/Approval connects/)).toBeVisible();
  await click("Allow and continue");
  const connected = await redeem(page, request, reconnect);
  expect(connected.sub).toBe(grant.sub);
  expect((await next.info()).status()).toBe(401);

  // Leave an independent session behind, then end it from the same account.
  await page.context().clearCookies();
  await page.goto("/login");
  await click("Sign in with a passkey");
  await follow("Sessions");
  await expect(page.getByRole("heading", { name: "Sessions", exact: true })).toBeVisible();
  const end = page.getByRole("button", { name: "End session", exact: true });
  for (let i = 0; i < 10 && !await end.count(); i++) {
    const more = page.getByRole("button", { name: "Next page" });
    if (!await more.count()) break;
    const old = await more.getAttribute("value");
    await more.click();
    // "Next page" becomes "Loading…" while the request is in flight.
    // The submitted cursor stays on the button until the next page renders.
    await expect.poll(() => page.locator('button[name="cursor"]').evaluateAll(
      (buttons, cursor) => buttons.some(button => button.getAttribute("value") === cursor), old,
    )).toBe(false);
  }
  await expect(end).toBeVisible();
  await end.click();
  await click("Verify and continue");
  await expect(page.getByRole("status")).toHaveText("Session ended.");
  expect((await connected.info()).status()).toBe(200);
  await click("End all sessions");
  await click("Verify and continue");
  await expect(page).toHaveURL("/login");
  expect((await connected.info()).status()).toBe(401);
  await click("Sign in with a passkey");
  await follow("Passkeys");
  await click("Add passkey");
  await expect(page.getByRole("status")).toHaveText("Passkey added.");
  await page.getByRole("article").first().getByRole("button", { name: "Report lost passkey" }).click();
  await click("Verify and continue");
  await expect(page).toHaveURL("/login");
  expect((await page.request.get("/api/account")).status()).toBe(401);
  await click("Sign in with a passkey");
  await expect(page.getByText(updated)).toBeVisible();
  expect((await (await page.request.get("/api/account")).json()).passkeys).toHaveLength(1);
  await page.goto("/account");
  await follow("Sign out");
  await click("Sign out");
  await expect(page.getByRole("status")).toContainText("signed out");
  await page.goto("/account");
  await expect(page).toHaveURL("/login");
  await click("Sign in with a passkey");
  await expect(page.getByText(updated)).toBeVisible();
  await follow("Sign out");
  await click("Sign out");
  await expect(page.getByRole("status")).toContainText("signed out");
  expect(csp).toEqual([]);
});

test("a developer can issue and rotate credentials, sign in with a shared ID and revoke grants", async ({ page, request }) => {
  test.setTimeout(60_000);
  await authenticator(page);
  const click = (name: string) => page.getByRole("button", { name, exact: true }).click();
  await page.goto("/signup");
  await page.getByLabel("Email address").fill("developer-" + randomBytes(8).toString("hex") + "@example.org");
  await click("Send confirmation link");
  await expect(page.getByRole("heading", { name: "Check your inbox" })).toBeVisible();
  await openMail(page, "signup");
  await click("Confirm email");
  await click("Create passkey");
  await page.getByRole("link", { name: "Continue to sign in" }).click();
  await click("Sign in with a passkey");
  await page.getByRole("link", { name: "Developers" }).click();
  await page.setViewportSize({ width: 320, height: 680 });
  const callback = "https://reports.localhost:48572/callback";
  await page.getByLabel("Client name").fill("Reports");
  await page.getByLabel("HTTPS callback URL").fill(callback);
  await page.getByRole("checkbox").check();
  await click("Verify and register");

  const modal = page.getByRole("dialog", { name: "Client secret" });
  async function saveSecret() {
    await expect(modal).toBeVisible();
    expect(await modal.evaluate(dialog => dialog.scrollWidth <= dialog.clientWidth)).toBe(true);
    const secret = await modal.locator("pre").innerText();
    expect(secret.length).toBeGreaterThan(32);
    const leaked = await page.evaluate(value => [location.href, JSON.stringify(localStorage), JSON.stringify(sessionStorage)]
      .some(entry => entry.includes(value)), secret);
    expect(leaked).toBe(false);
    await click("I saved the secret");
    await expect(page.locator("pre")).toHaveCount(0);
    await page.reload();
    await expect(page.getByText("Reports", { exact: true })).toBeVisible();
    await expect(page.locator("pre")).toHaveCount(0);
    expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(true);
    return secret;
  }
  const app = { id: await modal.locator("code").innerText(), callback };
  const secret = await saveSecret();
  const inventory = await page.request.get("/api/clients");
  expect(inventory.headers()["cache-control"]).toBe("no-store");
  expect((await inventory.text()).includes(secret)).toBe(false);
  expect((await inventory.json()).clients).toMatchObject([{
    client_id: app.id, client_name: "Reports", self_service: true, scopes: ["openid"], enabled: true,
  }]);

  await startAuthorization(page, "openid", "none", app);
  await expect(page).toHaveURL(/error=consent_required/);
  const flow = await startAuthorization(page, "openid", "login", app);
  await expect(page.getByText(/Unverified app/)).toBeVisible();
  await click("Sign in with a passkey");
  await expect(page.getByRole("heading")).toContainText("Reports");
  await expect(page.getByText(/Unverified app/)).toBeVisible();
  await expect(page.getByText("https://reports.localhost:48572", { exact: true })).toBeVisible();
  await expect(page.getByText(/receives the same ID/)).toBeVisible();
  await click("Allow and continue");
  const issued = await redeem(page, request, flow, secret);
  expect(await (await issued.info()).json()).toEqual({ sub: issued.sub });

  const other = await startAuthorization(page, "openid", "consent");
  await click("Allow and continue");
  const peer = await redeem(page, request, other);
  expect(peer.sub).toBe(issued.sub);

  await page.goto("/account/apps");
  await expect(page.getByText(/Unverified app/)).toContainText("https://reports.localhost:48572");
  await page.goto("/account/clients");
  await click("Rotate secret");
  await click("Verify and continue");
  const replacement = await saveSecret();
  expect(replacement !== secret).toBe(true);
  expect((await issued.info()).status()).toBe(401);
  const next = await redeem(page, request, await startAuthorization(page, "openid", "none", app), replacement);
  expect(next.sub).toBe(issued.sub);
  await page.goto("/account/clients");
  await click("Revoke authorizations");
  await click("Verify and continue");
  await expect(page.getByRole("status")).toBeVisible();
  expect((await next.info()).status()).toBe(401);
  await click("Disable client");
  await click("Verify and continue");
  await expect(page.getByText("Disabled", { exact: true })).toBeVisible();
  await expect(page.getByRole("button", { name: /Enable client|Rotate secret/ })).toHaveCount(0);
  expect((await peer.info()).status()).toBe(200);
});

test.describe("administrator", () => {
  test.use({ locale: "ja-JP", timezoneId: "Asia/Tokyo" });

  test("Japanese setup, independent user, protected administration and navigation", async ({ browser, page, baseURL, request }, testInfo) => {
    test.setTimeout(90_000);
    const target = await browser.newPage({ baseURL, ignoreHTTPSErrors: true, locale: "en-US" });
    await authenticator(target);
    const address = "member-" + randomBytes(6).toString("hex") + "@example.net";
    try {
      await target.goto("/signup");
      await target.getByLabel("Email address", { exact: true }).fill(address);
      await target.getByRole("button", { name: "Send confirmation link" }).click();
      await expect(target.getByRole("heading", { name: "Check your inbox" })).toBeVisible();
      await openMail(target, "signup");
      await target.getByRole("button", { name: "Confirm email" }).click();
      await target.getByRole("button", { name: "Create passkey" }).click();
      await target.getByRole("link", { name: "Continue to sign in" }).click();
      await target.getByRole("button", { name: "Sign in with a passkey" }).click();
      await expect(target.getByText(address)).toBeVisible();
      expect(await target.evaluate(() => localStorage.getItem("flint.loginEmails"))).toBeNull();
      await target.goto("/admin");
      await expect(target.getByRole("heading", { name: "Administrator access required" })).toBeVisible();

      await authenticator(page);
      const response = await page.request.get("/__setup");
      expect(response.status()).toBe(200);
      const { grant } = await response.json();
      await page.goto("/setup#grant=" + grant);
      await expect(page).toHaveURL("/setup");
      const click = (name: string) => page.getByRole("button", { name, exact: true }).click();
      const follow = (name: string) => page.getByRole("link", { name, exact: true }).click();
      await expect(page.getByRole("heading", { name: "最初の管理者を登録" })).toBeVisible();
      await expect(page.locator("summary")).toHaveText("利用規約");
      await page.screenshot({ path: testInfo.outputPath("setup-ja.png") });
      await page.locator("select[data-language]").selectOption("en");
      await expect(page.getByRole("heading", { name: "Set up the first administrator" })).toBeVisible();
      await page.locator("select[data-language]").selectOption("ja");
      await click("パスキーを作成");
      await follow("ログインに進む");
      expect((await page.request.get("/__setup")).status()).toBe(409);
      await click("パスキーでログイン");
      await follow("管理画面");
      expect((await (await page.request.get("/api/account")).json()).profile)
        .toEqual({ locale: "ja-JP", zoneinfo: "Asia/Tokyo" });
      await expect(page.getByRole("heading", { name: "概要" })).toBeVisible();
      await page.screenshot({ path: testInfo.outputPath("admin-ja.png"), fullPage: true });
      await follow("ユーザー");
      await page.getByRole("searchbox").fill(address);
      await click("検索");
      await page.getByRole("link").filter({ hasText: address }).click();
      await expect(page.getByRole("heading", { name: address })).toBeVisible();

      let proofs = 0;
      page.on("request", request => {
        if (request.url().endsWith("/api/passkeys/begin") && request.postDataJSON().mode === "reauth") proofs++;
      });
      await click("アカウントを停止");
      await click("キャンセル");
      expect(proofs).toBe(0);
      for (const [label, expected] of [["アカウントを停止", "アカウントを再開"], ["アカウントを再開", "管理者に変更"],
        ["管理者に変更", "管理者権限を解除"], ["管理者権限を解除", "管理者に変更"]]) {
        await click(label);
        await click("本人確認して続ける");
        await expect(page.getByRole("button", { name: expected, exact: true })).toBeVisible();
        await expect(page.getByRole("status")).toHaveText("変更を保存しました。");
      }
      expect(proofs).toBe(4);
      expect((await target.request.get("/api/account")).status()).toBe(401);
      await page.setViewportSize({ width: 320, height: 680 });
      const userPath = new URL(page.url()).pathname;
      for (const path of [userPath, "/admin", "/admin/users", "/admin/administrators", "/admin/audit",
        "/admin/appearance", "/admin/system", "/admin/mail", "/admin/smtp", "/admin/terms", "/admin/clients", "/admin/keys"]) {
        await page.goto(path);
        await expect(page.locator("html")).toHaveAttribute("lang", "ja");
        await expect(page.locator(".admin h1")).toBeVisible();
        await page.evaluate(() => document.fonts.ready);
        expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth), path).toBe(true);
        if (path === "/admin") {
          await click("メニュー");
          await expect(page.getByRole("link", { name: "監査ログ" })).toBeVisible();
          await click("メニュー");
          await page.screenshot({ path: testInfo.outputPath("admin-mobile.png"), fullPage: true });
        }
      }
      await page.goto("/admin/clients");
      await page.locator("select[data-language]").selectOption("en");
      await page.getByText("New client", { exact: true }).click();
      const create = page.locator("details").filter({ has: page.getByText("New client", { exact: true }) });
      await create.getByLabel("Client ID", { exact: true }).fill("notes-test");
      await create.getByLabel("Client name", { exact: true }).fill("Notes test");
      await create.getByLabel("HTTPS callback URLs, one per line").fill("https://notes.localhost:48572/callback");
      await create.getByLabel("Owner", { exact: true }).fill("notes");
      await create.getByText("Service settings").click();
      await create.getByLabel("Support URL").fill("https://notes.localhost:48572/help");
      await create.getByLabel("Allow rotating refresh tokens").check();
      await create.getByRole("checkbox", { name: "profile" }).check();
      await create.getByRole("checkbox", { name: "nickname" }).check();
      await create.getByRole("checkbox", { name: /I verified control/ }).check();
      expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(true);
      await click("Verify and register");
      await expect(page.getByRole("dialog", { name: "Client secret" })).toBeVisible();
      const firstSecret = await page.getByRole("dialog").locator("pre").textContent();
      expect(firstSecret).toBeTruthy();
      await click("I saved the secret");
      await expect(page.locator("pre")).toHaveCount(0);
      await page.getByText("Notes test", { exact: true }).click();
      const entry = page.locator("details").filter({ has: page.getByText("Notes test", { exact: true }) });
      await entry.getByText("Edit registration", { exact: true }).click();
      await entry.getByText("Service settings").click();
      await expect(entry.getByLabel("Support URL")).toHaveValue("https://notes.localhost:48572/help");
      await expect(entry.getByLabel("Allow rotating refresh tokens")).toBeChecked();
      await entry.getByLabel("Client name", { exact: true }).fill("Updated test");
      await entry.getByRole("checkbox", { name: /I verified control/ }).check();
      await click("Verify and save");
      await expect(page.getByText("Updated test", { exact: true })).toBeVisible();
      await expect(page.locator("pre")).toHaveCount(0);
      for (const [label, next] of [["Disable client", "Enable client"], ["Enable client", "Disable client"]]) {
        await click(label);
        await click("Verify and continue");
        await expect(page.getByRole("button", { name: next })).toBeVisible();
      }
      await click("Rotate secret");
      await click("Verify and continue");
      await expect(page.getByRole("dialog", { name: "Client secret" })).toBeVisible();
      expect((await page.getByRole("dialog").locator("pre").textContent()) !== firstSecret).toBe(true);
      await click("I saved the secret");
      await expect(page.locator("pre")).toHaveCount(0);
      await page.reload();
      await expect(page.getByText("Updated test", { exact: true })).toBeVisible();
      await expect(page.locator("html")).toHaveAttribute("lang", "en");
      expect(proofs).toBe(9);

      await page.setViewportSize({ width: 1360, height: 900 });
      await follow("Appearance");
      const displayName = page.getByLabel("Display name", { exact: true });
      const englishSignIn = "Sign in to 月明かり ID with your fingerprint, face, device PIN or security key.";
      const japaneseSignIn = "指紋や顔、端末の PIN、セキュリティキーで 月明かり ID にログインできます。";
      await expect(displayName).toHaveValue("flint");
      await expect(page.getByRole("radio", { name: "Monochrome" })).toBeChecked();
      await displayName.fill("  月明かり ID  ");
      await page.getByRole("radio", { name: "Harbor" }).check();
      await expect(page.locator("figure")).toContainText(englishSignIn);
      await expect(page.locator("html")).toHaveAttribute("data-theme", "mono");
      await expect(page.locator(".brand")).toHaveText("flint");
      expect(await (await target.request.get("/api/appearance")).json())
        .toMatchObject({ display_name: "flint", theme: "mono" });
      await page.locator("select[data-language]").selectOption("ja");
      await expect(page.locator("figure")).toContainText(japaneseSignIn);
      await page.screenshot({ path: testInfo.outputPath("appearance-preview.png"), fullPage: true });
      await click("本人確認して保存");
      await expect(page.getByRole("status")).toHaveText("外観を保存しました。");
      await expect(page.locator("html")).toHaveAttribute("data-theme", "harbor");
      await expect(page.locator(".brand")).toHaveText("月明かり ID");
      await expect(page).toHaveTitle("外観 · 月明かり ID");
      await page.reload();
      await expect(page.getByLabel("表示名", { exact: true })).toHaveValue("月明かり ID");
      await expect(page.getByRole("radio", { name: "港" })).toBeChecked();
      await expect(page.getByRole("button", { name: "本人確認して保存" })).toBeDisabled();
      expect(proofs).toBe(10);

      await follow("メール送信設定");
      await page.locator("select[data-language]").selectOption("en");
      const host = page.getByLabel("SMTP host", { exact: true });
      await expect(host).toHaveValue("relay.example.org");
      await host.fill("smtp.example.net");
      await page.getByLabel("From address").fill("alerts@example.net");
      await page.getByLabel("Sender name").fill("Example notifications");
      await page.getByLabel("Minimum TLS version").selectOption("1.3");
      const tls = page.locator("select[name=tls_mode]");
      const trust = page.locator("select[name=trust]");
      const mtls = page.locator("select[name=client_cert_action]");
      const method = page.locator("select[name=auth_method]");
      const upload = (name: string, buffer: Buffer) => page.locator(`input[name=${name}]`).setInputFiles({
        name: name + ".pem", mimeType: "text/plain", buffer,
      });
      await tls.selectOption("implicit");
      await expect(page.getByLabel("Port", { exact: true })).toHaveValue("465");
      await trust.selectOption("custom");
      await upload("ca_pem", smtpCertificate(true).cert);
      const pair = smtpCertificate(false);
      await mtls.selectOption("replace");
      await upload("client_cert_pem", pair.cert);
      await upload("client_key_pem", pair.key);
      const login = page.locator("select[name=password_action]");
      await login.selectOption("replace");
      await method.selectOption("login");
      await page.getByLabel("Username", { exact: true }).fill("example");
      const secret = randomBytes(16).toString("hex");
      const relaySecret = randomBytes(16).toString("hex");
      await page.getByLabel("New SMTP password").fill(secret);
      const saveSMTP = async () => {
        const saved = page.waitForResponse(res => res.url().endsWith("/api/admin/smtp") && res.request().method() === "POST");
        await click("Verify and save");
        const response = await saved;
        expect(response.status()).toBe(200);
        const body = await response.text();
        expect(body.includes(secret) || body.includes(relaySecret) || body.includes("-----BEGIN")).toBe(false);
        await expect(page.locator("input[name=version]").first()).toHaveValue(JSON.parse(body).version);
        await expect(page.getByRole("status")).toHaveText("Change saved.");
      };
      await saveSMTP();
      await expect(login).toHaveValue("keep");
      await page.reload();
      await expect(page.getByLabel("Sender name")).toHaveValue("Example notifications");
      await expect(page.getByLabel("Minimum TLS version")).toHaveValue("1.3");
      await expect(tls).toHaveValue("implicit");
      await expect(trust).toHaveValue("custom");
      await expect(method).toHaveValue("login");
      await expect(mtls).toHaveValue("keep");
      await expect(page.locator("input[name=ca_pem]")).toHaveValue("");
      await expect(page.locator("input[name=client_key_pem]")).toHaveCount(0);
      await expect(page.locator("input[type=password]")).toHaveCount(0);
      await page.getByLabel("Sender name").fill("Updated sender");
      await saveSMTP();
      await expect(mtls).toHaveValue("keep");
      await mtls.selectOption("clear");
      await saveSMTP();
      await expect(mtls.locator("option[value=keep]")).toHaveCount(0);
      await expect(login).toHaveValue("keep");
      await host.fill("different.example.net");
      await expect(page.getByRole("button", { name: "Verify and save" })).toBeDisabled();

      await click("Use Google Workspace SMTP Relay");
      const username = page.getByLabel("Username", { exact: true });
      await expect(login).toHaveValue("replace");
      await expect(username).toHaveValue("");
      await expect(page.getByLabel("New SMTP password")).toHaveValue("");
      expect(proofs).toBe(13);
      await username.fill("sender@example.org");
      await page.getByLabel("New SMTP password").fill(relaySecret);
      await saveSMTP();
      const read = page.waitForResponse("**/api/admin/smtp");
      await page.reload();
      expect((await (await read).text()).includes(relaySecret)).toBe(false);
      await expect(host).toHaveValue("smtp-relay.gmail.com");
      await expect(page.getByLabel("From address")).toHaveValue("alerts@example.net");
      await expect(page.getByLabel("Sender name")).toHaveValue("Updated sender");
      await expect(username).toHaveValue("sender@example.org");
      await expect(login).toHaveValue("keep");
      await expect(method).toHaveValue("plain");
      await expect(tls).toHaveValue("starttls");
      await expect(trust).toHaveValue("system");
      await expect(mtls).toHaveValue("clear");
      await expect(page.locator("input[type=password]")).toHaveCount(0);
      await login.selectOption("clear");
      await saveSMTP();
      await page.reload();
      await expect(host).toHaveValue("smtp-relay.gmail.com");
      await expect(login).toHaveValue("clear");
      await expect(login.locator("option[value=keep]")).toHaveCount(0);
      await expect(username).toHaveCount(0);
      await page.getByText("Restore startup settings", { exact: true }).click();
      await click("Verify and restore");
      await expect(host).toHaveValue("relay.example.org");
      await expect(login).toHaveValue("clear");
      expect(proofs).toBe(16);

      // A different browser with no session sees only published terms.
      const beforeTerms = proofs;
      await follow("Terms of service");
      await click("Customize this version");
      const english = "Account terms\nWrite to support@example.org.";
      const japanese = "アカウント利用規約\nお問い合わせ先は support@example.org です。";
      const termsLanguage = page.locator("select[name=language]");
      const termsBody = page.locator("#terms-body");
      await termsBody.fill(english);
      await termsLanguage.selectOption("ja");
      await termsBody.fill(japanese);
      await page.locator("select[name=fallback]").selectOption("ja");
      expect(await (await target.request.get("/api/terms")).json()).toEqual({ default_language: "", texts: {} });
      expect((await target.request.get("/api/admin/terms")).status()).toBe(401);
      await click("Verify and save");
      await expect(page.getByRole("status")).toHaveText("Change saved.");
      expect(proofs).toBe(beforeTerms + 1);
      await page.reload();
      await expect(termsBody).toHaveValue(english);
      await expect(page.locator("select[name=fallback]")).toHaveValue("ja");
      expect(await (await target.request.get("/api/terms")).json()).toEqual({
        default_language: "ja", texts: { en: english, ja: japanese },
      });
      await target.goto("/signup");
      await target.locator("summary").click();
      const publicTerms = target.getByRole("region");
      await expect(publicTerms).toHaveText(english);
      await target.locator("select[data-language]").selectOption("es");
      await expect(publicTerms).toHaveAttribute("lang", "ja");
      await expect(publicTerms).toHaveText(japanese);
      await target.locator("select[data-language]").selectOption("en");
      await test.step("App approval requires the published edition and supports narrower sharing", async () => {
        await target.goto("/login");
        await target.getByRole("button", { name: "Sign in with a passkey" }).click();
        await expect(target.getByText(address)).toBeVisible();
        const flow = await startAuthorization(target, "openid email", "consent");
        const allow = target.getByRole("button", { name: "Allow and continue" });
        await expect(allow).toBeDisabled();
        await expect(target.getByRole("region")).toHaveText(english);
        await target.getByRole("button", { name: "I accept these terms" }).click();
        await target.getByRole("checkbox", { name: "Email address" }).uncheck();
        await allow.click();
        const signedIn = await redeem(target, request, flow);
        expect((await (await signedIn.info()).json()).email).toBeUndefined();
        await target.context().clearCookies();
        await target.goto("/signup");
      });
      await page.getByText("Restore standard terms", { exact: true }).click();
      await click("Verify and restore");
      await expect(page.getByRole("button", { name: "Customize this version" })).toBeVisible();
      expect(proofs).toBe(beforeTerms + 2);
      await target.reload();
      await target.locator("summary").click();
      await expect(publicTerms).toContainText("月明かり ID");
      await expect(publicTerms).toContainText("Important notices");

      // A different browser with no session sees the public settings.
      await target.goto("/login");
      await expect(target.locator("html")).toHaveAttribute("data-theme", "harbor");
      await expect(target.locator("svg[data-pattern]")).toHaveAttribute("data-pattern", "harbor");
      await expect(target.getByRole("link", { name: "月明かり ID home" })).toBeVisible();
      await expect(target).toHaveTitle("Sign in · 月明かり ID");
      await expect(target.locator("main")).toContainText(englishSignIn);
      await target.locator("select[data-language]").selectOption("ja");
      await expect(target.locator("main")).toContainText(japaneseSignIn);
      await target.locator("select[data-language]").selectOption("en");
      await target.getByRole("button", { name: "Sign in with a passkey" }).click();
      await expect(target.getByText(address)).toBeVisible();

      await test.step("The member can read the retired edition and export a copy of their account", async () => {
        await target.locator("summary").filter({ hasText: "Terms accepted" }).click();
        await expect(target.getByText(english)).toBeVisible();
        const pendingDownload = target.waitForEvent("download");
        await target.getByRole("button", { name: "Download account data" }).click();
        const download = await pendingDownload;
        expect(download.suggestedFilename()).toBe("account.json");
        const data = JSON.parse(await readFile(await download.path(), "utf8"));
        expect(data).toMatchObject({
          email: address, accepted: [{ language: "en" }], services: [{ client_id: "journal", connected: true }],
        });
        expect(data.passkeys[0]).not.toHaveProperty("id");
      });
      await test.step("Deletion requests preserve access and show administrative follow-up", async () => {
        await target.getByRole("checkbox", { name: /ready for an administrator/ }).check();
        await target.getByRole("button", { name: "Request deletion" }).click();
        await expect(target.getByText(/journal · Pending/)).toBeVisible();
        await page.goto("/admin/users");
        await page.locator("summary").filter({ hasText: "Deletion requests" }).click();
        await page.getByRole("combobox", { name: "journal" }).selectOption("follow-up");
        await click("Verify and update");
        await expect(page.getByRole("status")).toContainText("Change saved.");
        await target.reload();
        await expect(target.getByText(/journal · Follow-up required/)).toBeVisible();
        await expect(target.getByText(address)).toBeVisible();
      });
    } finally {
      await target.close();
    }
  });
});

test("OIDC account selection preserves the session until a different passkey verifies", async ({ page, request }) => {
  const device = await authenticator(page);
  const click = (name: string) => page.getByRole("button", { name, exact: true }).click();
  const signIn = () => click("Sign in with a passkey");
  const first = randomBytes(8).toString("hex") + "@example.net";
  const second = randomBytes(8).toString("hex") + "@example.net";
  async function enroll(email: string) {
    await page.goto("/signup");
    await page.getByLabel("Email address", { exact: true }).fill(email);
    await click("Send confirmation link");
    await expect(page.getByRole("heading", { name: "Check your inbox" })).toBeVisible();
    await openMail(page, "signup");
    await click("Confirm email");
    await click("Create passkey");
    await page.getByRole("link", { name: "Continue to sign in" }).click();
  }

  await enroll(first);
  await signIn();
  await expect(page.getByText(first)).toBeVisible();
  await device.clear();
  await enroll(second);
  const flow = await startAuthorization(page, "openid email", "select_account consent");
  await expect(page.getByRole("heading")).toHaveText("Choose an account");
  await expect(page.locator("form input, form select")).toHaveCount(0);
  // Cancel a single prompt. Subsequent calls use the virtual authenticator.
  await page.evaluate(() => {
    Object.defineProperty(navigator.credentials, "get", {
      configurable: true,
      value: async () => {
        Reflect.deleteProperty(navigator.credentials, "get");
        throw new DOMException("Cancelled", "NotAllowedError");
      },
    });
  });
  await signIn();
  await expect(page.getByRole("alert")).toContainText("prompt closed");
  expect((await (await page.request.get("/api/account")).json()).email).toBe(first);

  await device.bogusSignature(true);
  const rejected = page.waitForResponse("**/api/passkeys/finish");
  await signIn();
  expect((await rejected).status()).toBe(401);
  await expect(page.getByRole("alert")).toContainText("Try another passkey");
  expect((await (await page.request.get("/api/account")).json()).email).toBe(first);

  await device.bogusSignature(false);
  await signIn();
  await expect(page.getByText(second)).toBeVisible();
  await click("Allow and continue");
  const signedIn = await redeem(page, request, flow);
  expect((await (await signedIn.info()).json()).email).toBe(second);

  // Storage failure must not turn a confirmed login into an apparent failure.
  await page.addInitScript(() => {
    Object.defineProperty(window, "localStorage", { get() { throw new DOMException("blocked", "SecurityError"); } });
  });
  await page.goto("/login");
  await signIn();
  await expect(page.getByText(second)).toBeVisible();
});
