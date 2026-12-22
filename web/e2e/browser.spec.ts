import { test, expect, type Page } from "@playwright/test";
import { basename } from "node:path";
import { matchingChoices, profileChoices, searchKey } from "../app/lib/client/usecase/profileChoices";

const origin = "https://localhost:48572";
const client = { client_id: "journal", client_name: "Field notes", claims: ["email", "nickname"] };
const account = {
  id: "a1", email: "mika@example.net", admin: false, avatar_seed: "80a17d12ef1bfd72", profile: {},
  passkeys: [{ id: "firstcredential" }, { id: "secondcredential" }],
};

// Exercise the production bundle. Only its browser API responses are stubbed.
test.beforeEach(async ({ page }) => {
  await page.route(origin + "/**", async (route) => {
    const { pathname } = new URL(route.request().url());
    if (pathname.startsWith("/api/")) {
      const fixtures: Record<string, object> = {
        "/api/account": account,
        "/api/appearance": { display_name: "flint", theme: "mono", version: "initial" },
        "/api/terms": { default_language: "", texts: {} },
        "/api/clients": { issuer: origin, clients: [] },
        "/api/consents": { clients: [client] },
        "/api/flow": { client_id: client.client_id, client_name: client.client_name,
          redirect_origin: "https://journal.example", self_service: false },
        "/api/security": { sessions: [], next: "" },
        "/api/consent": { ...client, redirect_uri: "https://journal.example/finish", self_service: false, scopes: ["openid", "email", "profile"], email: account.email },
      };
      const json = fixtures[pathname];
      return route.fulfill({ status: json ? 200 : 404, json: json ?? {} });
    }
    const file = pathname.startsWith("/assets/") ? "assets/" + basename(pathname) :
      pathname === "/favicon.svg" ? "favicon.svg" : "index.html";
    return route.fulfill({ path: "build/client/" + file });
  });
});

async function fits(page: Page) {
  await page.evaluate(() => document.fonts.ready);
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(true);
}

async function centeredLogin(page: Page) {
  for (const action of [
    page.getByRole("button", { name: "Sign in with a passkey" }),
    page.getByRole("link", { name: "Create an account" }),
  ]) {
    await expect(action).toBeVisible();
    const offset = await action.evaluate(node => {
      const rect = node.getBoundingClientRect();
      return (rect.left + rect.right - document.documentElement.clientWidth) / 2;
    });
    expect(Math.abs(offset)).toBeLessThan(1);
  }
}

test("sign-in, keyboard help and narrow deep links", async ({ page }, testInfo) => {
  await page.goto("/login");
  await centeredLogin(page);
  await expect(page).toHaveTitle("Sign in · flint");
  await expect(page.locator(".brand")).toHaveText("flint");
  await fits(page);
  await expect(page.locator("html")).toHaveCSS("background-color", "rgb(255, 255, 255)");
  await page.screenshot({ path: testInfo.outputPath("login.png") });
  await page.getByRole("button", { name: "Help" }).press("Enter");
  await expect(page.getByRole("dialog")).toBeVisible();
  await page.keyboard.press("Escape");
  await expect(page.getByRole("dialog")).toBeHidden();
  await expect(page.getByRole("button", { name: "Help" })).toBeFocused();
  await page.setViewportSize({ width: 320, height: 650 });
  for (const path of ["/login", "/signup", "/recovery", "/verify-email", "/setup", "/account", "/account/apps", "/account/clients",
    "/account/profile", "/account/passkeys", "/account/sessions", "/consent?flow=f", "/logout"]) {
    await page.goto(path);
    await expect(page.locator("h1")).toBeVisible();
    await expect(page.getByText("Page unavailable")).toHaveCount(0);
    await fits(page);
    if (path === "/login") await centeredLogin(page);
    if (!path.startsWith("/account")) await expect(page.locator('svg[data-pattern="mono"]')).toBeVisible();
    if (path === "/login" || path === "/account/profile") {
      await page.screenshot({ path: testInfo.outputPath(basename(path) + "-narrow.png"), fullPage: true });
    }
  }
});

test("app context comes only from a bound issuer flow and signup pause leaves a recovery path", async ({ page }) => {
  await page.setViewportSize({ width: 320, height: 650 });
  await page.route("**/api/signup", route => route.fulfill({ status: 503, json: { error: "signup_paused" } }));
  await page.goto("/login?flow=f&client_name=untrusted");
  await expect(page.getByText(client.client_name)).toBeVisible();
  await expect(page.locator("main")).not.toContainText("untrusted");
  await page.getByRole("link", { name: "Create an account" }).click();
  await expect(page.getByText(client.client_name)).toBeVisible();
  await page.getByLabel("Email address").fill(account.email);
  await page.getByRole("button", { name: "Send confirmation link" }).click();
  await expect(page.getByRole("alert")).toContainText("New signups are paused");
  await expect(page.getByRole("link", { name: "Sign in", exact: true })).toHaveAttribute("href", "/login?flow=f");
  await page.getByRole("link", { name: "Recover access" }).click();
  await expect(page).toHaveURL("/recovery?flow=f");
  await expect(page.getByText(client.client_name)).toBeVisible();
  await fits(page);
  await page.route("**/api/flow?*", route => route.fulfill({ status: 400, json: { error: "invalid_request" } }));
  for (const route of ["login", "signup", "recovery"]) {
    await page.goto("/" + route + "?flow=expired&client_name=untrusted");
    await expect(page.getByRole("alert")).toContainText("Return to the app");
    await expect(page.locator("main")).not.toContainText("untrusted");
    await expect(page.locator("main form")).toHaveCount(0);
  }
});

test("a browser without enrollment support leaves signup and recovery links unconsumed", async ({ page }) => {
  await page.addInitScript(() => Object.defineProperty(navigator, "credentials", { value: {} }));
  const posts: string[] = [];
  page.on("request", request => { if (request.method() === "POST") posts.push(request.url()); });
  for (const purpose of ["signup", "recovery"]) {
    await page.goto("/verify-email?purpose=" + purpose + "#token=test");
    await expect(page.getByRole("alert")).toContainText("outside your mail app");
    await expect(page.getByRole("button", { name: purpose === "signup" ? "Confirm email" : "Continue recovery" })).toBeDisabled();
    await expect(page).toHaveURL("/verify-email?purpose=" + purpose);
  }
  expect(posts).toEqual([]);
  await page.goto("/verify-email?purpose=email#token=address");
  await expect(page.getByRole("button", { name: "Confirm new email" })).toBeEnabled();
});

test("private passkey labels stay local until verified and long names reflow in each language", async ({ page }) => {
  const label = "鍵".repeat(64);
  await page.route("**/api/account", route => route.fulfill({ json: {
    ...account, passkeys: [{ id: "test", label, created_at: "2026-01-05T00:00:00Z" }, account.passkeys[1]],
  } }));
  const posts: string[] = [];
  page.on("request", request => { if (request.method() === "POST") posts.push(request.url()); });
  await page.setViewportSize({ width: 320, height: 650 });
  await page.goto("/account/passkeys");
  const row = page.getByRole("article", { name: label });
  await row.locator("summary").click();
  await row.locator("input[name=label]").fill("🔑".repeat(65));
  await row.getByRole("button", { name: "Verify and save" }).click();
  await expect(page.getByRole("alert")).toContainText("Up to 64 characters");
  for (const lang of ["ja", "fr", "es", "en"]) {
    await page.locator("select[data-language]").selectOption(lang);
    await expect(row.locator("input[name=label]")).toHaveValue("🔑".repeat(65));
    await fits(page);
  }
  expect(posts).toEqual([]);
});

test("successful enrollment survives an expired app request with no automatic callback", async ({ page }) => {
  await page.route("**/api/signup", route => route.fulfill({ json: {} }));
  await page.route("**/api/verify", route => route.fulfill({ json: { grant: "one-use" } }));
  await page.route("**/api/passkeys/begin", route => route.fulfill({ json: { challenge: "abc", publicKey: {} } }));
  await page.route("**/api/passkeys/finish", route => route.fulfill({ json: {} }));
  await page.goto("/signup?flow=short");
  await page.getByLabel("Email address").fill(account.email);
  await page.getByRole("button", { name: "Send confirmation link" }).click();
  await expect(page.getByText("Check your inbox")).toBeVisible();
  await expect(page.getByRole("link", { name: "Recover access" })).toHaveAttribute("href", "/recovery?flow=short");
  await page.route("**/api/flow?*", route => route.fulfill({ status: 400, json: { error: "invalid_request" } }));
  await page.goto("/verify-email?purpose=signup#token=single");
  await page.evaluate(() => {
    class Passkey {
      static parseCreationOptionsFromJSON() { return {}; }
      toJSON() { return { id: "test" }; }
    }
    Object.defineProperty(window, "PublicKeyCredential", { value: Passkey });
    Object.defineProperty(navigator, "credentials", { value: { create: async () => new Passkey() } });
  });
  await page.getByRole("button", { name: "Confirm email" }).click();
  await page.getByRole("button", { name: "Create passkey" }).click();
  await expect(page.getByRole("heading", { name: "Account ready" })).toBeVisible();
  await expect(page.getByRole("status")).toContainText("Return to the app");
  await expect(page.getByRole("link", { name: "Continue to sign in" })).toHaveAttribute("href", "/login");
});

test("partial self session views use protected POST continuations and identify the current session", async ({ page }) => {
  const now = new Date().toISOString();
  const row = { auth_time: now, last_activity: now, expires: now, current: true, id: "session-one" };
  await page.route("**/api/security", route => {
    const body = route.request().postDataJSON();
    expect(body.action).toBe("sessions");
    if (!body.cursor) return route.fulfill({ json: { sessions: [], next: "private-page" } });
    expect(body.cursor).toBe("private-page");
    return route.fulfill({ json: { sessions: [row, { ...row, current: false, id: "session-two" }], next: "" } });
  });
  await page.setViewportSize({ width: 320, height: 650 });
  await page.goto("/account/sessions");
  await expect(page.getByText("No active sessions on this page.")).toBeVisible();
  await page.getByRole("button", { name: "Next page" }).click();
  await expect(page.getByText("Current session", { exact: true })).toBeVisible();
  await expect(page.getByRole("link", { name: "Sign out of this session" })).toHaveAttribute("href", "/logout");
  await expect(page.getByRole("button", { name: "End session" })).toHaveCount(1);
  await expect(page).toHaveURL("/account/sessions");
  await fits(page);
  await page.getByRole("button", { name: "End session" }).click();
  await expect(page.getByRole("dialog")).toContainText("session-two");
  await page.keyboard.press("Escape");
  await page.getByRole("button", { name: "End all sessions" }).click();
  await expect(page.getByRole("dialog")).toContainText("60 seconds");
  await fits(page);
});

test("signup keeps the initiating flow, shows pending and rate limit, then permits retry", async ({ page }) => {
  let release!: () => void;
  const gate = new Promise<void>((resolve) => { release = resolve; });
  let attempts = 0;
  await page.route("**/api/signup", async (route) => {
    expect(route.request().headers()["content-type"]).toBe("application/json");
    expect(route.request().postDataJSON()).toEqual({ email: account.email });
    attempts++;
    await gate;
    await route.fulfill({ status: attempts === 1 ? 429 : 202, json: {} });
  });
  await page.goto("/login?flow=abc&select=1");
  await expect(page.getByRole("heading", { name: "Choose an account" })).toBeVisible();
  await page.getByRole("link", { name: "Create an account" }).click();
  await expect(page).toHaveURL("/signup?flow=abc");
  await page.getByLabel("Email address").fill(account.email);
  await page.getByRole("button", { name: "Send confirmation link" }).click();
  await expect(page.getByRole("button", { name: "Sending…" })).toBeDisabled();
  release();
  await expect(page.getByRole("alert")).toContainText("Too many attempts");
  await page.getByRole("button", { name: "Send confirmation link" }).click();
  await expect(page.getByRole("link", { name: "Continue to sign in" })).toHaveAttribute("href", "/login?flow=abc");
});

test("signup shows all four complete terms without sending mail or losing the OIDC flow", async ({ page }) => {
  await page.setViewportSize({ width: 320, height: 650 });
  const posts: string[] = [];
  page.on("request", request => { if (request.method() === "POST") posts.push(request.url()); });
  await page.goto("/signup?flow=pending");
  await page.locator("[name=email]").fill(account.email);
  await expect(page.getByText(/These notices contain no advertising/)).toBeVisible();
  await expect(page.getByText(/language and time zone can prefill/)).toBeVisible();
  await page.locator("summary").press("Enter");
  const body = page.getByRole("region");
  for (const [lang, notice, ads, contact] of [
    ["en", "Important notices", "advertising or promotional content", "Changes to these terms and contact"],
    ["ja", "重要なお知らせ", "広告・宣伝は含めません", "規約の変更とお問い合わせ"],
    ["es", "Avisos importantes", "publicidad ni contenido promocional", "Cambios en las condiciones y contacto"],
    ["fr", "Informations importantes", "publicité ni contenu promotionnel", "Modifications des conditions et contact"],
  ]) {
    await page.locator("select[data-language]").selectOption(lang);
    await expect(body).toHaveAttribute("lang", lang);
    await expect(body).toContainText("flint");
    await expect(body).toContainText("7. " + notice);
    await expect(body).toContainText(ads);
    await expect(body).toContainText("8. " + contact);
    await expect(page.locator("[name=email]")).toHaveValue(account.email);
    await fits(page);
  }
  await body.press("End");
  await expect.poll(() => body.evaluate(element => element.scrollTop)).toBeGreaterThan(0);
  await expect(page).toHaveURL("/signup?flow=pending");
  expect(posts).toEqual([]);
});

test("terms retry keeps the email, renders only the published edition and preserves an enrollment grant", async ({ page }) => {
  let reads = 0;
  const custom = "<b>Service</b>\n" + "a".repeat(16000);
  await page.route("**/api/terms", route => {
    reads++;
    if (reads === 1) return route.fulfill({ status: 503 });
    if (reads === 2) return route.fulfill({ json: { default_language: "ja", texts: {} } });
    return route.fulfill({ json: { default_language: "ja", texts: { ja: custom, es: "Mis condiciones" } } });
  });
  await page.setViewportSize({ width: 320, height: 650 });
  await page.goto("/signup");
  await page.getByLabel("Email address").fill(account.email);
  const send = page.getByRole("button", { name: "Send confirmation link" });
  const retry = page.getByRole("button", { name: "Retry" });
  for (let i = 0; i < 2; i++) {
    await expect(page.getByRole("alert")).toContainText("couldn’t load");
    await expect(send).toBeDisabled();
    await expect(page.locator("summary")).toHaveCount(0);
    await retry.click();
  }
  await expect(send).toBeEnabled();
  await expect(page.getByLabel("Email address")).toHaveValue(account.email);
  await page.locator("summary").click();
  await expect(page.getByText(/Translation unavailable/)).toContainText("日本語");
  const body = page.getByRole("region");
  await expect(body).toHaveAttribute("lang", "ja");
  await expect(body).toHaveText(custom, { useInnerText: true });
  await expect(body.locator("b")).toHaveCount(0);
  await fits(page);

  const posts: object[] = [];
  await page.route("**/api/verify", route => {
    posts.push(route.request().postDataJSON());
    return route.fulfill({ json: { grant: "enrollment" } });
  });
  await page.goto("/verify-email?purpose=signup#token=confirmation");
  await page.locator("summary").click();
  await expect(body).toHaveAttribute("lang", "ja");
  expect(posts).toEqual([]);
  await page.getByRole("button", { name: "Confirm email" }).click();
  await expect(page.getByRole("button", { name: "Create passkey" })).toBeEnabled();
  await page.locator("select[data-language]").selectOption("es");
  await expect(body).toHaveText("Mis condiciones");
  await page.locator("select[data-language]").selectOption("en");
  await expect(page.getByRole("button", { name: "Create passkey" })).toBeEnabled();
  expect(posts).toEqual([{ purpose: "signup", token: "confirmation" }]);
  expect(reads).toBe(4);
  for (const path of ["/recovery", "/verify-email?purpose=email#token=change", "/verify-email?purpose=recovery#token=recover"]) {
    await page.goto(path);
    await expect(page.locator("h1")).toBeVisible();
    const panels = page.locator("summary");
    if (path === "/recovery") {
      await expect(panels).toHaveText(["Use a recovery code"]);
    } else {
      await expect(panels).toHaveCount(0);
    }
  }
  expect(reads).toBe(4);
});

test("terms editor preserves drafts, checks UTF-8 size and previews language fallback", async ({ page }) => {
  await page.route("**/api/account", route => route.fulfill({ json: { ...account, admin: true } }));
  await page.route("**/api/admin/terms", route => route.fulfill({ json: {
    version: "v1", default_language: "", texts: {},
  } }));
  await page.setViewportSize({ width: 320, height: 650 });
  await page.goto("/admin/terms");
  const language = page.locator("select[name=language]");
  const editor = page.locator("textarea");
  const save = page.getByRole("button", { name: "Verify and save" });
  await page.getByRole("button", { name: "Customize this version" }).click();
  await expect(editor).toHaveValue(/Important notices/);
  await editor.fill("Draft <b>terms</b>");
  await language.selectOption("ja");
  await expect(editor).toHaveValue("");
  await expect(page.getByRole("region")).toHaveText("Draft <b>terms</b>");
  await expect(page.getByRole("region")).toHaveAttribute("lang", "en");
  await editor.fill("あ".repeat(5462));
  await expect(save).toBeDisabled();
  await expect(editor).toHaveAttribute("aria-invalid", "true");
  await editor.fill("あ".repeat(5461) + "x");
  await expect(save).toBeEnabled();
  await editor.fill("日本語の規約");
  await page.locator("select[name=fallback]").selectOption("ja");
  await language.selectOption("en");
  await expect(editor).toHaveValue("Draft <b>terms</b>");
  for (const lang of ["fr", "es", "ja", "en"]) {
    await page.locator("select[data-language]").selectOption(lang);
    await expect(page.locator("html")).toHaveAttribute("lang", lang);
    await fits(page);
  }
  await language.selectOption("fr");
  await expect(page.getByRole("region")).toHaveText("日本語の規約");
  await page.getByRole("button", { name: "Discard changes" }).click();
  await expect(editor).toHaveCount(0);
  await expect(page.getByRole("region")).toContainText("Informations importantes");
});

test("no token sent on GET or without a click, and no secrets persist in the URL", async ({ page }) => {
  const sent: unknown[] = [];
  await page.route("**/api/verify", async (route) => {
    sent.push(route.request().postDataJSON());
    await route.fulfill({ status: 401, json: { error: "unauthorized" } });
  });
  await page.goto("/verify-email?purpose=recovery#token=temporary");
  const confirm = page.getByRole("button", { name: "Continue recovery" });
  await expect(confirm).toBeVisible();
  await expect(page).toHaveURL("/verify-email?purpose=recovery");
  expect(sent).toEqual([]);
  await confirm.click();
  await expect(page.getByRole("alert")).toContainText("expired");
  expect(sent).toEqual([{ token: "temporary", purpose: "recovery" }]);
  await expect(page.getByRole("link", { name: "Request a new link" })).toHaveAttribute("href", "/recovery");
  await page.goto("/verify-email?purpose=bootstrap#grant=one-use");
  await expect(page.getByRole("button", { name: "Create passkey" })).toBeVisible();
  await expect(page).toHaveURL("/verify-email?purpose=bootstrap");
  expect(sent).toHaveLength(1);
});

for (const allow of [true, false]) {
  test("consent sends " + (allow ? "approval" : "denial") + " to the issuer", async ({ page }) => {
    await page.route(origin + "/api/consent", async (route) => {
      expect(route.request().postDataJSON()).toEqual({ flow: "f", allow });
      await route.fulfill({ json: { redirect: "https://journal.example/finish" } });
    });
    await page.route("https://journal.example/**", (route) => route.fulfill({ body: "Back at app" }));
    await page.goto("/consent?flow=f&redirect=https://unrelated.example/");
    await expect(page.getByRole("heading")).toContainText(client.client_name);
    await expect(page.getByText("https://journal.example", { exact: true })).toBeVisible();
    await expect(page.getByText(/receives the same ID/)).toBeVisible();
    await expect(page.getByText(/unrelated.example/)).toHaveCount(0);
    await expect(page.getByText("Email address")).toBeVisible();
    await expect(page.getByText(account.email)).toBeVisible();
    await page.getByRole("button", { name: allow ? "Allow and continue" : "Deny access" }).click();
    await expect(page).toHaveURL("https://journal.example/finish");
  });
}

test("withdraw personal consent without disconnecting the app", async ({ page }) => {
  let withdrawn = false;
  await page.route("**/api/consents", (route) =>
    route.fulfill({ json: { clients: [{ ...client, claims: withdrawn ? [] : client.claims }] } }));
  await page.route("**/api/withdraw", async (route) => {
    expect(route.request().postDataJSON()).toEqual({ client_id: "journal" });
    withdrawn = true;
    await route.fulfill({ json: {} });
  });
  await page.goto("/account/apps");
  await page.getByRole("button", { name: "Withdraw access" }).click();
  await expect(page.getByText("Account identifier only")).toBeVisible();
  await expect(page.getByRole("button", { name: "Withdraw access" })).toHaveCount(0);
  await page.getByRole("button", { name: "Disconnect" }).click();
  await expect(page.getByRole("dialog")).toContainText(client.client_name);
  await page.getByRole("button", { name: "Cancel" }).click();
  await expect(page.getByText("Account identifier only")).toBeVisible();
});

test("language fallback preserves form input, preference and profile locale", async ({ page }) => {
  await page.goto("/signup");
  await page.getByLabel("Email address").fill(account.email);
  await page.locator("select[data-language]").selectOption("ja");
  await expect(page.getByLabel("メールアドレス")).toHaveValue(account.email);
  await expect(page.locator("html")).toHaveAttribute("lang", "ja");
  await page.reload();
  await expect(page.getByRole("heading", { name: "アカウントを作成" })).toBeVisible();
  await page.goto("/account/profile");
  await expect(page.getByRole("combobox", { name: "言語タグ" })).toHaveValue("");
  await page.getByRole("combobox", { name: "言語タグ" }).fill("fr-CA");
  await page.locator("select[data-language]").selectOption("en");
  await expect(page.getByRole("combobox", { name: "Language tag" })).toHaveValue("fr-CA");
  await expect(page.locator("html")).toHaveAttribute("lang", "en");
});

test("registration independently retries available language and zone hints", async ({ page }) => {
  const profiles: unknown[] = [];
  await page.route("**/api/passkeys/begin", route => route.fulfill({ json: { challenge: "abc", publicKey: {} } }));
  await page.route("**/api/passkeys/finish", route => {
    profiles.push(route.request().postDataJSON().initial_profile);
    return route.fulfill({ status: profiles.length < 3 ? 400 : 200, json: {} });
  });
  await page.goto("/setup#grant=one-use");
  const create = page.getByRole("button", { name: "Create passkey" });
  await expect(create).toBeVisible();
  await page.evaluate(() => {
    class Passkey {
      static parseCreationOptionsFromJSON() { return {}; }
      static parseRequestOptionsFromJSON() { return {}; }
      toJSON() { return { id: "test" }; }
    }
    Object.defineProperty(window, "PublicKeyCredential", { value: Passkey });
    Object.defineProperties(navigator, {
      credentials: { value: { create: async () => new Passkey() } },
      languages: { value: ["not_valid"] },
      language: { value: "fr-ca", configurable: true },
    });
    Object.defineProperty(Intl.DateTimeFormat.prototype, "resolvedOptions", {
      configurable: true, value: () => { throw new Error("Unavailable"); },
    });
  });
  const rejectedAttempt = async () => {
    const finish = page.waitForResponse("**/api/passkeys/finish");
    await create.click();
    expect((await finish).status()).toBe(400);
    await expect(create).toBeEnabled();
  };
  await rejectedAttempt();
  expect(profiles).toStrictEqual([{ locale: "fr-CA" }]);
  await page.evaluate(() => {
    Object.defineProperty(navigator, "language", { value: "" });
  });
  await rejectedAttempt();
  expect(profiles).toStrictEqual([{ locale: "fr-CA" }, undefined]);
  await page.evaluate(() => {
    Object.defineProperty(Intl.DateTimeFormat.prototype, "resolvedOptions", { value: () => ({ timeZone: "Asia/Tokyo" }) });
  });
  await create.click();
  await expect(page.getByRole("heading", { name: "Account ready" })).toBeVisible();
  expect(profiles).toStrictEqual([{ locale: "fr-CA" }, undefined, { zoneinfo: "Asia/Tokyo" }]);
});

test("primary language results group variants and preserve original tags", () => {
  for (const current of ["", "ja-JP", "ja-jp", "en-NZ-x-custom", "PT-br"]) {
    const all = profileChoices("locale", "ja", current);
    const results = (query: string, details = false) =>
      matchingChoices(all, "locale", searchKey(query), details).map(choice => choice.value);
    expect(results("")).toHaveLength(186);
    expect(results("日本語")).toEqual(["ja"]);
    expect(results("Japanese")).toEqual(["ja"]);
    expect(results("ja-jp")).toEqual([current === "ja-jp" ? current : "ja-JP"]);
    expect(results("zh-")).toEqual(expect.arrayContaining(["zh-Hans", "zh-Hant"]));
    expect(results("português", true)).toEqual(expect.arrayContaining(["pt", current === "PT-br" ? current : "pt-BR", "pt-PT"]));
    const detailed = results("", true);
    expect(new Set(detailed.map(tag => tag.toLowerCase())).size).toBe(detailed.length);
    if (current) expect(detailed).toContain(current);
  }
});

test("profile offers searchable language names, cities and UTC offsets and can be cleared", async ({ page }) => {
  const saves: unknown[] = [];
  await page.route("**/api/profile", async route => {
    saves.push(route.request().postDataJSON());
    await route.fulfill({ json: {} });
  });
  await page.goto("/account/profile");
  const locale = page.getByRole("combobox", { name: "Language tag" });
  const zone = page.getByRole("combobox", { name: "Time zone" });
  const save = page.getByRole("button", { name: "Save profile" });
  await expect(page.locator('[name="preferred_username"]')).toHaveCount(0);
  await expect(locale).toHaveValue("");
  await expect(zone).toHaveValue("");
  await page.getByRole("checkbox", { name: "Include regions and scripts" }).check();
  await locale.fill("português");
  await page.getByRole("option", { name: /pt-BR/ }).click();
  await expect(locale).toHaveValue("pt-BR");
  await zone.fill("new york");
  await zone.press("ArrowDown");
  await zone.press("Enter");
  await expect(zone).toHaveValue("America/New_York");
  await zone.fill("UTC+5:45");
  await page.getByRole("option", { name: /Kathmandu/ }).click();
  await save.click();
  await expect(page.getByText("Profile saved.")).toBeVisible();
  expect(saves).toEqual([{ profile: { locale: "pt-BR", zoneinfo: "Asia/Kathmandu" } }]);
  await locale.fill("not a language");
  await locale.press("Tab");
  await expect(locale).toHaveAttribute("aria-invalid", "true");
  await save.click();
  await expect(locale).toBeFocused();
  await locale.fill("");
  await zone.fill("");
  await save.click();
  await expect.poll(() => saves).toEqual([{ profile: { locale: "pt-BR", zoneinfo: "Asia/Kathmandu" } }, { profile: {} }]);
});

test.describe("profile on a touch screen", () => {
  test.use({ hasTouch: true });
  test("select, cancel or remove a tag without silently changing the saved case", async ({ page }) => {
    const saves: unknown[] = [];
    const profile = { locale: "ja-jp" };
    await page.route("**/api/account", route => route.fulfill({ json: { ...account, profile } }));
    await page.route("**/api/profile", route => {
      saves.push(route.request().postDataJSON());
      return route.fulfill({ json: {} });
    });
    await page.goto("/account/profile");
    const locale = page.getByRole("combobox", { name: "Language tag" });
    await expect(locale).toHaveValue("ja-jp");
    await page.locator("select[data-language]").selectOption("ja");
    await page.locator("select[data-language]").selectOption("en");
    await page.getByLabel("Nickname").fill("Yuki");
    await page.getByRole("button", { name: "Save profile" }).tap();
    await expect(page.getByText("Profile saved.")).toBeVisible();
    expect(saves).toEqual([{ profile: { nickname: "Yuki", locale: "ja-jp" } }]);
    const tags = page.getByRole("listbox", { name: "Search languages" }).getByRole("option");
    await locale.fill("日本語");
    await expect(tags).toHaveCount(1);
    await expect(tags).toHaveText(/Japanese.*ja$/);
    await locale.press("Escape");
    await expect(locale).toHaveValue("ja-jp");
    await locale.fill("ja-JP");
    await expect(tags).toHaveCount(1);
    await expect(tags).toHaveText(/ja-jp$/);
    await page.getByRole("button", { name: "Cancel language search" }).tap();
    await expect(locale).toHaveValue("ja-jp");
    await locale.fill("zh-han");
    await page.getByRole("option", { name: /zh-Hant/ }).tap();
    await expect(locale).toHaveValue("zh-Hant");
    await locale.fill("pt-br");
    await locale.press("ArrowDown");
    await locale.press("Enter");
    await expect(locale).toHaveValue("pt-BR");
    await page.getByRole("button", { name: "Clear language tag" }).tap();
    await expect(locale).toHaveValue("");
  });
});

test("profile previews use a stable local icon and load external images only on request", async ({ page }) => {
  let seed = account.avatar_seed;
  let profile: { picture?: string } = {};
  let saves = 0;
  const urls: string[] = [];
  const good = "https://images.example.org/photo.svg";
  const bad = "https://images.example.org/missing.svg";
  await page.route("**/api/account", route => route.fulfill({ json: { ...account, profile, avatar_seed: seed } }));
  await page.route("**/api/profile", route => {
    profile = route.request().postDataJSON().profile;
    saves++;
    return route.fulfill({ json: {} });
  });
  await page.route("https://images.example.org/**", async route => {
    urls.push(route.request().url());
    expect(await route.request().headerValue("referer")).toBeNull();
    if (route.request().url() !== good) return route.fulfill({ status: 404 });
    return route.fulfill({ contentType: "image/svg+xml", body: '<svg xmlns="http://www.w3.org/2000/svg" width="8" height="8"><circle r="4"/></svg>' });
  });
  await page.goto("/account/profile");
  const picture = page.getByLabel("Picture URL");
  const icon = page.getByRole("img", { name: "Default profile icon" });
  const markup = () => icon.evaluate(node => node.outerHTML);
  const initial = await markup();
  expect(initial.length).toBeLessThan(1200);
  expect(initial).not.toContain(seed);
  expect(initial).not.toContain(account.email);
  seed = "12e743f85d842a90";
  await page.reload();
  expect(await markup()).not.toBe(initial);
  seed = account.avatar_seed;
  await page.reload();
  expect(await markup()).toBe(initial);
  const preview = page.getByRole("button", { name: "Preview picture" });
  for (const invalid of ["http://images.example.org", "https://user:secret@images.example.org", "data:image/png,abc"]) {
    await picture.fill(invalid);
    await expect(page.getByText(/Enter a valid HTTPS URL/)).toBeVisible();
    await expect(preview).toHaveCount(0);
    await expect(icon).toBeVisible();
  }
  await picture.fill(bad);
  await expect(preview).toBeVisible();
  expect(urls).toEqual([]);
  await preview.click();
  await expect(page.getByText(/could not load/)).toBeVisible();
  expect(await markup()).toBe(initial);
  await picture.fill(good);
  await preview.click();
  const image = page.getByRole("img", { name: "Profile picture preview" });
  await expect(image).toBeVisible();
  await expect(icon).toHaveCount(0);
  expect(saves).toBe(0);
  const save = page.getByRole("button", { name: "Save profile" });
  await save.click();
  await expect(page.getByText("Profile saved.")).toBeVisible();
  expect(profile).toEqual({ picture: good });
  await page.reload();
  await expect(picture).toHaveValue(good);
  await expect(icon).toBeVisible();
  expect(urls).toEqual([bad, good]);
  await preview.click();
  await expect(image).toBeVisible();
  await picture.fill("");
  expect(await markup()).toBe(initial);
  await save.click();
  await expect(page.getByText("Profile saved.")).toBeVisible();
  expect(profile).toEqual({});
  await page.reload();
  expect(await markup()).toBe(initial);
});

test("profile keeps existing values not in the picker when editing a nickname", async ({ page }) => {
  const profile = { locale: "en-NZ-x-custom", zoneinfo: "Etc/GMT+3" };
  await page.route("**/api/account", route => route.fulfill({ json: { ...account, profile } }));
  await page.route("**/api/profile", async route => {
    expect(route.request().postDataJSON()).toEqual({ profile: { nickname: "Mika", ...profile } });
    await route.fulfill({ json: {} });
  });
  await page.goto("/account/profile");
  await page.getByLabel("Nickname").fill("Mika");
  await page.getByRole("button", { name: "Save profile" }).click();
  await expect(page.getByText("Profile saved.")).toBeVisible();
});

test("202 keeps link confirmation pending in all languages without a new request", async ({ page }) => {
  const writes: string[] = [];
  page.on("request", request => {
    if (request.method() === "POST") writes.push(new URL(request.url()).pathname);
  });
  await page.route("**/api/verify", route => route.fulfill({ status: 202, json: { status: "accepted" } }));
  await page.setViewportSize({ width: 320, height: 650 });
  await page.goto("/verify-email?purpose=email#token=temporary");
  const submit = page.getByRole("button", { name: "Confirm new email" });
  await submit.click();
  await expect(page.getByRole("status")).toContainText("Request accepted");
  await expect(submit).toBeDisabled();
  await expect(page.getByRole("alert")).toHaveCount(0);
  await expect(page.getByRole("link", { name: "Request a new link" })).toHaveCount(0);
  await expect(page.getByText("Email updated")).toHaveCount(0);
  for (const [language, prompt] of [["ja", "再送せず"], ["es", "No la vuelvas a enviar"],
    ["fr", "Ne la renvoyez pas"], ["en", "Please don’t submit it again"]]) {
    await page.locator("select[data-language]").selectOption(language);
    await expect(page.getByRole("status")).toContainText(prompt);
    await fits(page);
  }
  expect(writes).toEqual(["/api/verify"]);
});

test("202 on withdrawal keeps the existing permissions visible without claiming success", async ({ page }) => {
  await page.route("**/api/withdraw", route => route.fulfill({ status: 202, json: { status: "accepted" } }));
  await page.goto("/account/apps");
  await page.getByRole("button", { name: "Withdraw access" }).click();
  await expect(page.getByRole("status")).toContainText("Request accepted");
  await expect(page.getByRole("alert")).toHaveCount(0);
  await expect(page.getByRole("checkbox", { name: "Email address" })).toBeVisible();
});

test("202 on code replacement cannot display new codes or trigger another replacement", async ({ page }) => {
  await page.route("**/api/access-status", route => route.fulfill({ json: { remaining: 0, linked: false } }));
  await page.route("**/api/passkeys/begin", route => route.fulfill({ json: { challenge: "abc", publicKey: {} } }));
  await page.route("**/api/passkeys/finish", route => route.fulfill({ json: { proof: "one-use" } }));
  await page.route("**/api/recovery-codes", route => route.fulfill({ status: 202, json: { codes: ["unconfirmed"] } }));
  await page.goto("/account/passkeys");
  await page.evaluate(() => {
    class Passkey {
      static parseRequestOptionsFromJSON() { return {}; }
      toJSON() { return { id: "test" }; }
    }
    Object.defineProperty(window, "PublicKeyCredential", { value: Passkey });
    Object.defineProperty(navigator, "credentials", { value: { get: async () => new Passkey() } });
  });
  const submit = page.getByRole("button", { name: "Generate new codes" });
  await submit.click();
  await expect(page.getByRole("status")).toContainText("Request accepted");
  await expect(page.getByText("unconfirmed")).toHaveCount(0);
  await expect(page.getByRole("alert")).toHaveCount(0);
  await expect(submit).toBeDisabled();
});

test("localized notices are safe and switch without consuming a second link", async ({ page }) => {
  let calls = 0;
  await page.route("**/api/language", route => route.fulfill({ json: { language: "ja" } }));
  await page.route("**/api/verify", route => {
    calls++;
    return route.fulfill({ status: 400, json: { error: "never disclose this detail" } });
  });
  await page.goto("/verify-email?purpose=signup#token=temporary");
  await page.getByRole("button", { name: "メールアドレスを確認" }).click();
  await expect(page.getByRole("alert")).toContainText("有効期限切れ");
  await page.locator("select[data-language]").selectOption("en");
  await expect(page.getByRole("alert")).toContainText("expired");
  await expect(page.getByText(/never disclose/)).toHaveCount(0);
  expect(calls).toBe(1);
});

test("administrators inspect pending mail and confirmed Whistle IDs without delivery controls", async ({ page }) => {
  await page.setViewportSize({ width: 320, height: 650 });
  await page.route("**/api/account", route => route.fulfill({ json: { ...account, admin: true } }));
  const publication = "W".repeat(256);
  const mail = { deadline: "2027-01-07T00:00:00Z", topic: "mail.auth", purpose: "signup" };
  const items = [
    { ...mail, publication_state: "accepted", publication_id: publication },
    { ...mail, topic: "mail.notification", purpose: "key-added", publication_state: "pending" },
    { ...mail, publication_state: "lookup-only" },
    { ...mail, publication_state: "quarantined" },
  ];
  await page.route("**/api/admin/read", route => {
    const { view } = route.request().postDataJSON();
    if (view === "overview") return route.fulfill({ json: { mail_pending: items.length } });
    expect(view).toBe("mail");
    return route.fulfill({ json: { items } });
  });
  await page.goto("/admin");
  const link = page.locator('main a[href="/admin/mail"]');
  await expect(link).toHaveCount(1);
  await expect(link).toContainText("4");
  await link.click();
  const rows = page.locator("main article");
  await expect(rows).toHaveCount(4);
  await expect(rows.first()).toContainText("flint.mail.auth");
  await expect(rows.nth(1)).toContainText("flint.mail.notification");
  await expect(rows.locator(".admin-heading span")).toHaveText([
    "Accepted by Whistle", "Awaiting confirmation", "Checking admission", "Quarantined",
  ]);
  await expect(page.locator("main")).toContainText("dead-letter queue");
  for (const [lang, title] of Object.entries({
    ja: "送信待ちメール", fr: "E-mails en attente", es: "Correos pendientes", en: "Pending mail",
  })) {
    await page.locator("select[data-language]").selectOption(lang);
    await expect(page.locator("h1")).toHaveText(title);
    await expect(rows.getByText("Publication ID", { exact: true })).toHaveCount(1);
    await expect(rows.first().getByText(publication)).toBeVisible();
    await expect(page.locator("main button, main form")).toHaveCount(0);
    await fits(page);
  }
});

test("admin filters post an email and carry it across an empty page without changing the URL", async ({ page }) => {
  await page.route("**/api/account", route => route.fulfill({ json: { ...account, admin: true } }));
  await page.route("**/api/admin/read", route => {
    const body = route.request().postDataJSON();
    expect(body.view).toBe("users");
    if (body.cursor) {
      expect(body).toMatchObject({ cursor: "more", email: account.email, admin: false, status: "active" });
      return route.fulfill({ json: { items: [{ ...account, status: "active" }] } });
    }
    return route.fulfill({ json: { items: [], cursor: body.email ? "more" : undefined } });
  });
  await page.goto("/admin/users");
  await page.getByRole("searchbox").fill(account.email);
  await page.getByLabel("Status").selectOption("active");
  await page.getByLabel("Role").selectOption("user");
  await page.getByRole("button", { name: "Search" }).click();
  await page.getByRole("button", { name: "Next page" }).click();
  await expect(page.getByText(account.email)).toBeVisible();
  await expect(page).toHaveURL("/admin/users");
});

test("appearance drafts, Japanese labels and the Gothic font across themes", async ({ page }, testInfo) => {
  await page.route("**/api/account", route => route.fulfill({ json: { ...account, admin: true } }));
  await page.route("**/api/language", route => route.fulfill({ json: { language: "ja" } }));
  const photos: string[] = [];
  page.on("request", req => {
    if (/\.(webp|png|jpe?g|avif)$/i.test(new URL(req.url()).pathname)) photos.push(req.url());
  });
  let theme = "mono";
  const publicName = "月明かり ID";
  await page.route("**/api/appearance", route => route.fulfill({
    json: { theme, display_name: publicName, version: "v1" },
  }));
  await page.setViewportSize({ width: 1360, height: 900 });
  await page.goto("/admin/appearance");
  const field = page.getByLabel("表示名", { exact: true });
  const save = page.getByRole("button", { name: "本人確認して保存" });
  await expect(save).toBeDisabled();
  for (const invalid of ["　", "a".repeat(65), "\u200B", "bad\u202Ename"]) {
    await field.fill(invalid);
    await expect(field).toHaveAttribute("aria-invalid", "true");
    await expect(save).toBeDisabled();
  }
  const draft = "🌸".repeat(64);
  await field.fill(draft);
  await expect(save).toBeEnabled();
  const preview = page.locator("figure");
  const instruction = (name: string) => `指紋や顔、端末の PIN、セキュリティキーで ${name} にログインできます。`;
  await expect(preview).toContainText(instruction(draft));
  await expect(preview).not.toContainText("メールアドレス");
  const themes = { mono: "モノクロ", night: "夜景", dawn: "夜明け", harbor: "港", sakura: "桜" };
  for (const [id, name] of Object.entries(themes)) {
    await page.getByRole("radio", { name, exact: true }).check();
    await expect(preview.locator("[data-theme]")).toHaveAttribute("data-theme", id);
    await expect(preview.locator("svg[data-pattern]")).toHaveAttribute("data-pattern", id);
    await expect(page.locator("html")).toHaveAttribute("data-theme", "mono");
  }
  await page.getByRole("button", { name: "変更を取り消す" }).click();
  await expect(field).toHaveValue(publicName);
  await expect(preview).toContainText(instruction(publicName));
  await expect(preview.locator("svg[data-pattern]")).toHaveAttribute("data-pattern", "mono");
  await expect(page.getByRole("radio", { name: "モノクロ" })).toBeChecked();
  await expect(save).toBeDisabled();
  const colors = new Set<string>();
  for (theme of Object.keys(themes)) {
    await page.goto("/login");
    await expect(page).toHaveTitle("ログイン · " + publicName);
    await expect(page.locator("html")).toHaveAttribute("data-theme", theme);
    await expect(page.locator("main")).toContainText(instruction(publicName));
    const pattern = page.locator("svg[data-pattern]");
    await expect(pattern).toBeVisible();
    await expect(pattern).toHaveAttribute("data-pattern", theme);
    await expect(pattern).toHaveAttribute("aria-hidden", "true");
    await expect(page.locator("body")).not.toContainText("Flint");
    colors.add(await page.locator("html").evaluate(node => getComputedStyle(node).backgroundColor));
    for (const selector of [".brand", "h1", "main button"]) {
      const family = await page.locator(selector).first().evaluate(node => getComputedStyle(node).fontFamily);
      expect(family).toContain("Hiragino Sans");
      expect(family).not.toMatch(/Newsreader|Mincho/);
    }
    await fits(page);
    await page.screenshot({ path: testInfo.outputPath(theme + "-login.png") });
  }
  expect(colors.size).toBe(5);
  expect(photos).toEqual([]);
});

test("issuer names are plain text in titles, prompts and narrow headers", async ({ page }) => {
  const name = "<strong>Example $& {service}</strong>".padEnd(64, "名");
  await page.route("**/api/account", route => route.fulfill({ json: { ...account, admin: true } }));
  await page.route("**/api/appearance", route => route.fulfill({
    json: { theme: "dawn", display_name: name, version: "v1" },
  }));
  await page.setViewportSize({ width: 320, height: 660 });
  for (const path of ["/login", "/account", "/admin/appearance"]) {
    await page.goto(path);
    await expect(page.locator(".brand bdi")).toHaveText(name);
    await expect(page.locator(".brand strong")).toHaveCount(0);
    if (path === "/admin/appearance") {
      await expect(page.locator("figure")).toContainText("Sign in to " + name + " with your fingerprint, face, device PIN or security key.");
    }
    await fits(page);
  }
  await page.goto("/login");
  await expect(page).toHaveTitle("Sign in · " + name);
  await expect(page.locator("main p").first()).toContainText(name);
  await page.getByRole("button", { name: "Help" }).click();
  await expect(page.getByRole("dialog")).toContainText(name);
});

test("appearance failures cannot overwrite the issuer with a fallback", async ({ page }) => {
  await page.route("**/api/account", route => route.fulfill({ json: { ...account, admin: true } }));
  await page.route("**/api/appearance", route => route.fulfill({
    json: { theme: "unrecognized", display_name: "Unexpected", version: "v1" },
  }));
  await page.goto("/admin/appearance");
  await expect(page.getByRole("alert")).toContainText("Couldn’t load");
  await expect(page.getByRole("textbox")).toHaveCount(0);
  await expect(page.locator("html")).toHaveAttribute("data-theme", "mono");
  await expect(page.locator(".brand")).toHaveText("localhost:48572");
});

test("account selection clears only legacy suggestions and sends just the login mode", async ({ page }, testInfo) => {
  await page.route("**/api/language", route => route.fulfill({ json: { language: "ja" } }));
  await page.addInitScript(email => {
    localStorage.setItem("flint.loginEmails", JSON.stringify([email]));
    localStorage.setItem("unrelated", "keep");
  }, account.email);
  const sent: object[] = [];
  await page.route("**/api/passkeys/begin", async route => {
    sent.push(route.request().postDataJSON());
    await route.fulfill({ status: 401, json: {} });
  });
  await page.setViewportSize({ width: 320, height: 670 });
  await page.goto("/login?flow=original&select=1");
  const submit = page.getByRole("button", { name: "パスキーでログイン" });
  await expect(submit).toBeVisible();
  await expect(page.locator("form input, form select")).toHaveCount(0);
  await expect(page.locator("main")).not.toContainText(account.email);
  await expect(page.getByRole("link", { name: "アカウントを作成" })).toHaveAttribute("href", "/signup?flow=original");
  await expect(page.getByRole("link", { name: "アカウントを復旧" })).toHaveAttribute("href", "/recovery?flow=original");
  expect(await page.evaluate(() => [localStorage.getItem("flint.loginEmails"), localStorage.getItem("unrelated")]))
    .toEqual([null, "keep"]);
  await fits(page);
  await page.screenshot({ path: testInfo.outputPath("choose-passkey.png") });
  expect(sent).toHaveLength(0);
  await submit.click();
  await expect(page.getByRole("alert")).toContainText("別のパスキー");
  expect(sent).toEqual([{ mode: "login" }]);
  await expect(page).toHaveURL("/login?flow=original&select=1");
});

test("unreadable or blocked storage still permits login without an email", async ({ page }) => {
  await page.addInitScript(() => {
    Object.defineProperty(window, "localStorage", { get() { throw new DOMException("blocked", "SecurityError"); } });
  });
  const sent: object[] = [];
  await page.route("**/api/passkeys/begin", async route => {
    sent.push(route.request().postDataJSON());
    await route.fulfill({ status: 401, json: {} });
  });
  await page.goto("/login");
  await expect(page.getByRole("button", { name: "Sign in with a passkey" })).toBeVisible();
  await expect(page.locator("form input, form select")).toHaveCount(0);
  await page.getByRole("button", { name: "Sign in with a passkey" }).click();
  await expect(page.getByRole("alert")).toContainText("Try another passkey");
  expect(sent).toEqual([{ mode: "login" }]);
});

test("Spanish and French cover setup, consent, errors and administration without losing the flow", async ({ page }) => {
  await page.setViewportSize({ width: 320, height: 650 });
  await page.goto("/login?flow=f");
  await page.getByRole("combobox", { name: "Display language" }).selectOption("es");
  await expect(page.locator("html")).toHaveAttribute("lang", "es");
  await expect(page.getByText("Inicia sesión en flint", { exact: false })).toBeVisible();
  await fits(page);
  await page.getByRole("link", { name: "Crear una cuenta" }).click();
  await expect(page).toHaveURL("/signup?flow=f");
  await page.getByLabel("Correo electrónico").fill(account.email);
  await page.getByRole("combobox", { name: "Idioma de la interfaz" }).selectOption("fr");
  await expect(page.getByLabel("Adresse e-mail")).toHaveValue(account.email);
  await page.route("**/api/signup", route => route.fulfill({ status: 429, json: {} }));
  await page.getByRole("button", { name: "Envoyer le lien de confirmation" }).click();
  await expect(page.getByRole("alert")).toContainText("Trop de tentatives");
  await page.goto("/consent?flow=f");
  await expect(page.locator("h1")).toContainText("Se connecter à " + client.client_name);
  await expect(page.getByText(account.email)).toBeVisible();
  await expect(page.getByRole("button", { name: "Autoriser et continuer" })).toBeVisible();
  await fits(page);
  await page.goto("/account/passkeys");
  await page.getByRole("button", { name: "Supprimer la clé d’accès 1" }).click();
  await expect(page.getByRole("dialog")).toContainText(account.passkeys[0].id.slice(0, 12));
  await fits(page);
  await page.keyboard.press("Escape");
  await page.goto("/setup#grant=one-use");
  await expect(page).toHaveURL("/setup");
  await expect(page.locator("h1")).toContainText("Configurer le premier compte administrateur");
  await page.getByRole("combobox", { name: "Langue d’affichage" }).selectOption("es");
  await expect(page.getByRole("button", { name: "Crear llave de acceso" })).toBeVisible();
  await fits(page);
  await page.route("**/api/account", route => route.fulfill({ json: { ...account, admin: true } }));
  await page.route("**/api/admin/read", route => route.fulfill({ json: { items: [] } }));
  await page.goto("/admin/users");
  await expect(page.locator("h1")).toHaveText("Usuarios");
  await expect(page.getByRole("button", { name: "Buscar" })).toBeVisible();
  await fits(page);
  await page.getByRole("combobox", { name: "Idioma de la interfaz" }).selectOption("fr");
  await expect(page.locator("h1")).toHaveText("Utilisateurs");
  await expect(page.getByRole("button", { name: "Rechercher" })).toBeVisible();
  await fits(page);
});

test("mail settings keep credentials private when editing a relay", async ({ page }, testInfo) => {
  await page.route("**/api/account", route => route.fulfill({ json: { ...account, admin: true } }));
  await page.route("**/api/admin/smtp", route => route.fulfill({ json: {
    host: "relay.example.org", port: 465, version: "current", minimum_tls: "1.3", from: "notice@example.org",
    tls_mode: "implicit", trust: "custom", has_client_cert: true, auth_method: "login",
    display_name: "Example", username: "notifications", has_password: true, overridden: true,
  } }));
  await page.goto("/admin/smtp");
  await expect(page.getByLabel("SMTP host")).toHaveValue("relay.example.org");
  const save = page.getByRole("button", { name: "Verify and save" });
  const login = page.getByRole("combobox", { name: "Authentication", exact: true });
  const client = page.locator("select[name=client_cert_action]");
  const ca = page.locator("input[name=ca_pem]");
  const workspace = page.getByRole("button", { name: "Use Google Workspace SMTP Relay" });
  const username = page.getByLabel("Username", { exact: true });
  const password = page.getByLabel("New SMTP password");
  const submitted: string[] = [];
  page.on("request", req => { if (req.method() === "POST") submitted.push(req.url()); });
  await expect(client).toHaveValue("keep");
  await expect(ca).toHaveValue("");
  await expect(save).toBeEnabled();
  await page.screenshot({ path: testInfo.outputPath("mail-settings.png"), fullPage: true });
  await page.setViewportSize({ width: 320, height: 680 });
  await page.getByLabel("Port", { exact: true }).fill("2525");
  await expect(save).toBeDisabled();
  await login.selectOption("replace");
  await expect(save).toBeDisabled();
  await expect(page.getByLabel("New SMTP password")).toHaveValue("");
  await expect(page.getByLabel("New SMTP password")).toHaveAttribute("type", "password");
  await login.selectOption("clear");
  await expect(page.getByLabel("Username", { exact: true })).toHaveCount(0);
  await expect(page.getByLabel("New SMTP password")).toHaveCount(0);
  await page.getByLabel("Port", { exact: true }).fill("465");
  await expect(save).toBeEnabled();
  await ca.setInputFiles({ name: "new-ca.pem", mimeType: "text/plain", buffer: Buffer.from("replacement") });
  await expect(save).toBeDisabled();
  await client.selectOption("replace");
  await login.selectOption("replace");
  await password.fill("discard-on-preset");
  for (const name of ["client_cert_pem", "client_key_pem"]) {
    await page.locator(`input[name=${name}]`).setInputFiles({
      name: name + ".pem", mimeType: "text/plain", buffer: Buffer.from("discard-on-preset"),
    });
  }
  await fits(page);

  await page.getByLabel("Sender name").fill("Updated name");
  await workspace.click();
  await expect(page.getByLabel("SMTP host")).toHaveValue("smtp-relay.gmail.com");
  await expect(page.getByLabel("Port", { exact: true })).toHaveValue("587");
  await expect(page.locator("select[name=tls_mode]")).toHaveValue("starttls");
  await expect(page.locator("select[name=minimum_tls]")).toHaveValue("1.2");
  await expect(page.locator("select[name=trust]")).toHaveValue("system");
  await expect(page.locator("select[name=auth_method]")).toHaveValue("plain");
  await expect(page.getByLabel("From address")).toHaveValue("notice@example.org");
  await expect(page.getByLabel("Sender name")).toHaveValue("Updated name");
  await expect(login).toHaveValue("replace");
  await expect(username).toHaveValue("");
  await expect(password).toHaveValue("");
  await expect(client).toHaveValue("clear");
  await expect(page.locator("input[type=file]")).toHaveCount(0);
  await expect(page.getByText(/relay rules/)).toBeVisible();
  await expect(page.getByText(/Check delivery separately/)).toBeVisible();
  for (const lang of ["ja", "fr", "es", "en"]) {
    await page.locator("select[data-language]").selectOption(lang);
    await expect(page.locator("html")).toHaveAttribute("lang", lang);
    await expect(page.getByRole("button", { name: /Google Workspace SMTP Relay/ })).toBeVisible();
    await fits(page);
  }
  await username.fill("relay-user@example.net");
  await password.fill("discard-on-gmail");
  await page.getByRole("button", { name: "Use Gmail settings" }).click();
  await expect(page.getByLabel("SMTP host")).toHaveValue("smtp.gmail.com");
  await expect(page.getByLabel("Port", { exact: true })).toHaveValue("587");
  await expect(page.locator("select[name=tls_mode]")).toHaveValue("starttls");
  await expect(page.locator("select[name=minimum_tls]")).toHaveValue("1.2");
  await expect(page.locator("select[name=trust]")).toHaveValue("system");
  await expect(page.locator("select[name=auth_method]")).toHaveValue("plain");
  await expect(page.getByLabel("Username", { exact: true })).toHaveValue("notice@example.org");
  await expect(login).toHaveValue("replace");
  await expect(page.getByLabel("New SMTP password")).toHaveValue("");
  await expect(client).toHaveValue("clear");
  await expect(page.locator("input[type=file]")).toHaveCount(0);
  await expect(page.getByText(/Google app password/)).toBeVisible();
  await page.getByLabel("From address").fill("mailbox@example.org");
  await expect(page.getByLabel("Username", { exact: true })).toHaveValue("mailbox@example.org");
  await password.fill("discard-on-workspace");
  await workspace.click();
  await expect(username).toHaveValue("");
  await expect(password).toHaveValue("");
  await expect(page.getByText(/Google app password/)).toHaveCount(0);
  await username.fill("mailbox@example.org");
  await page.getByLabel("From address").fill("alerts@example.org");
  await expect(username).toHaveValue("mailbox@example.org");
  await password.fill("discard-on-host-change");
  await page.getByLabel("SMTP host").fill("different.example.org");
  await expect(password).toHaveValue("");
  expect(submitted).toEqual([]);
  await fits(page);
});

test("account center accepts the displayed terms, links to service help and submits only selected claims", async ({ page }) => {
  let accepted = false;
  const terms = { default_language: "ja", texts: { ja: "共通規約" }, version: "v1" };
  await page.route("**/api/center", route => route.fulfill({ json: {
    account: account.id, terms, terms_required: !accepted,
    accepted: accepted ? [{ at: "2026-01-01T00:00:00Z", version: "v1" }] : [],
    notice: { default_language: "en", texts: { en: "Maintenance <b>today</b>" } },
  } }));
  await page.route("**/api/accept-terms", async route => {
    expect(route.request().postDataJSON()).toEqual({ account: account.id, version: "v1", language: "ja" });
    accepted = true;
    await route.fulfill({ json: {} });
  });
  await page.route("**/api/support", route => route.fulfill({ json: { support_url: "https://support.example/contact" } }));
  await page.route("**/api/consent?flow=f", route => route.fulfill({ json: {
    ...client, redirect_uri: "https://journal.example/finish", self_service: false, scopes: ["openid", "email", "profile", "api", "offline_access"], email: account.email,
    terms_required: true, terms_account: account.id, resource: "files",
  } }));
  await page.route(origin + "/api/consent", async route => {
    expect(route.request().postDataJSON()).toEqual({ flow: "f", allow: true, claims: ["nickname"] });
    await route.fulfill({ json: { redirect: "https://journal.example/finish" } });
  });
  await page.route("https://journal.example/**", route => route.fulfill({ body: "Back at app" }));
  await page.goto("/recovery");
  await expect(page.getByRole("link", { name: "Contact support" })).toHaveAttribute("href", "https://support.example/contact");
  await page.goto("/consent?flow=f");
  await expect(page.getByRole("button", { name: "Allow and continue" })).toBeDisabled();
  await expect(page.getByText("Maintenance <b>today</b>")).toBeVisible();
  await expect(page.getByText("共通規約")).toBeVisible();
  await page.getByRole("button", { name: "I accept these terms" }).click();
  await page.getByRole("checkbox", { name: "Email address" }).uncheck();
  await page.getByRole("button", { name: "Allow and continue" }).click();
  await expect(page).toHaveURL("https://journal.example/finish");
  await page.goto("/account");
  await expect(page.getByText("Terms accepted", { exact: false })).toBeVisible();
  await expect(page.getByRole("button", { name: "Download account data" })).toBeVisible();
  await expect(page.getByRole("button", { name: "Request deletion" })).toBeVisible();
});

test("partial withdrawal retains the other permission and approved service links", async ({ page }) => {
  let withdrawn = false;
  await page.route("**/api/consents", route => route.fulfill({ json: { clients: [{
    ...client, claims: withdrawn ? ["nickname"] : client.claims,
    management_uri: "https://journal.example/account", support_uri: "javascript:void(0)",
  }] } }));
  await page.route("**/api/withdraw-claims", async route => {
    expect(route.request().postDataJSON()).toEqual({ client_id: "journal", claims: ["email"] });
    withdrawn = true;
    await route.fulfill({ json: {} });
  });
  await page.goto("/account/apps");
  await expect(page.getByRole("link", { name: "Manage membership and data" })).toHaveAttribute("href", "https://journal.example/account");
  await expect(page.getByRole("link", { name: "Contact support" })).toHaveCount(0);
  await page.getByRole("checkbox", { name: "Email address" }).check();
  await page.getByRole("button", { name: "Withdraw selected permissions" }).click();
  await expect(page.getByRole("checkbox", { name: "Email address" })).toHaveCount(0);
  await expect(page.getByRole("checkbox", { name: "Nickname" })).toBeVisible();
});

test("access options show the configured issuer and invitation-only guidance", async ({ page }) => {
  await page.route("**/api/access-options", route => route.fulfill({ json: {
    invitation_only: true, external_issuer: "https://accounts.example.org",
  } }));
  await page.setViewportSize({ width: 320, height: 650 });
  await page.goto("/login?flow=example");
  await expect(page.getByRole("button", { name: /accounts\.example\.org/ })).toBeVisible();
  await fits(page);
  await page.getByRole("link", { name: "Create an account" }).click();
  await expect(page.getByText(/Registration is by invitation/)).toBeVisible();
  await expect(page.locator("input[name=email]")).toHaveCount(0);
  await expect(page.getByRole("link", { name: "Recover access" })).toHaveAttribute("href", "/recovery?flow=example");
  await page.getByRole("link", { name: "Back to sign in" }).click();
  await expect(page).toHaveURL("/login?flow=example");
  await page.goto("/login?external=pending");
  await expect(page.getByRole("status")).toContainText("Request accepted");
  await expect(page.getByRole("alert")).toHaveCount(0);
  await expect(page.getByRole("button", { name: "Continue to the app" })).toHaveCount(0);
  await page.goto("/login?external=failed");
  await expect(page.getByRole("alert")).toContainText("Sign-in failed.");
});

test("delegated support sees staff roles and recovery guidance without edit controls on narrow screens", async ({ page }) => {
  await page.setViewportSize({ width: 320, height: 720 });
  await page.route("**/api/account", route => route.fulfill({ json: { ...account, staff: "support", recovery_locked: true } }));
  const person = { ...account, id: "staff", email: "staff@example.net", status: "active", staff: "clients" };
  await page.route("**/api/admin/read", route => {
    const { view } = route.request().postDataJSON();
    return route.fulfill({ json: view === "users" ? { items: [person] } : view === "user" ? person : { items: [] } });
  });
  await page.goto("/admin/users");
  await expect(page.getByText("User · Client management")).toBeVisible();
  await expect(page.getByText("Invite a new user")).toHaveCount(0);
  await fits(page);
  await page.getByText(person.email).click();
  await expect(page.locator("dd").filter({ hasText: "User · Client management" })).toBeVisible();
  await expect(page.getByText(/Accounts with delegated access/)).toBeVisible();
  await expect(page.getByText("Verify and save")).toHaveCount(0);
  await expect(page.locator(".admin-actions")).toHaveCount(0);
  await fits(page);
  await page.goto("/account/passkeys");
  await expect(page.getByText(/Accounts with delegated access/)).toBeVisible();
  await expect(page.getByRole("button", { name: "Turn on email recovery" })).toHaveCount(0);
  await expect(page.getByRole("button", { name: "Generate new codes" })).toHaveCount(0);
  await fits(page);
});

test("terms history remains available after a reset and renders the originally accepted language", async ({ page }) => {
  const standard = { default_language: "", texts: {} };
  const at = "2026-01-01T00:00:00Z";
  await page.route("**/api/center", route => route.fulfill({ json: {
    account: account.id, terms: { ...standard, version: "reset" }, terms_required: false,
    accepted: [{ at, version: "v2" }], notice: standard,
  } }));
  await page.route("**/api/accepted-terms", route => {
    const request = route.request().postDataJSON();
    expect(request.account).toBe(account.id);
    const version = request.version;
    return route.fulfill({ json: {
      decision: { version, at, language: "ja", previous: version === "v2" ? "v1" : undefined },
      edition: { default_language: "en", texts: { en: "Other translation", ja: "規約 " + version } },
    } });
  });
  await page.goto("/account");
  await page.getByText("Terms accepted", { exact: false }).click();
  await expect(page.getByText("規約 v2")).toBeVisible();
  await page.getByRole("button", { name: "Earlier edition" }).click();
  await expect(page.getByText("規約 v1")).toBeVisible();
  await expect(page.getByText("Other translation")).toHaveCount(0);
  await expect(page.getByRole("button", { name: "Earlier edition" })).toHaveCount(0);
});

test("developer registration preserves unsaved values across languages and rejects invalid details before reauthentication", async ({ page }, testInfo) => {
  let proofs = 0;
  page.on("request", request => { if (request.url().endsWith("/api/passkeys/begin")) proofs++; });
  await page.goto("/account");
  await page.getByRole("link", { name: "Developers" }).click();
  await expect(page.getByText("Authorization Code + PKCE (S256)")).toBeVisible();
  const form = page.locator("form").filter({ has: page.locator("input[name=callback]") });
  const name = form.locator("input[name=name]");
  const callback = form.locator("input[name=callback]");
  await name.fill("実験用アプリ");
  await callback.fill("https://app.example/callback");
  await form.getByRole("checkbox").check();
  await page.screenshot({ path: testInfo.outputPath("developers.png"), fullPage: true });
  await page.setViewportSize({ width: 320, height: 680 });
  for (const [lang, title] of [["ja", "開発者向けアプリ管理"], ["fr", "Applications pour développeurs"],
    ["es", "Aplicaciones para desarrolladores"], ["en", "Applications for developers"]]) {
    await page.locator("select[data-language]").selectOption(lang);
    await expect(page.getByRole("heading", { name: title })).toBeVisible();
    await expect(name).toHaveValue("実験用アプリ");
    await expect(callback).toHaveValue("https://app.example/callback");
    await fits(page);
    if (lang === "ja") await page.screenshot({ path: testInfo.outputPath("developers-ja.png"), fullPage: true });
  }
  await name.fill("あ".repeat(27));
  await form.getByRole("button").click();
  await expect(page.getByRole("alert")).toContainText("80 UTF-8 bytes");
  await name.fill("Example");
  await callback.fill(origin + "/callback");
  await form.getByRole("button").click();
  await expect(page.getByRole("alert")).toContainText("different domain");
  expect(proofs).toBe(0);
});

test("self-service registration limits include disabled clients and administrators cannot edit or rotate credentials", async ({ page }) => {
  const clients = Array.from({ length: 5 }, (_, i) => ({
    client_id: "reports-" + i, client_name: "Reports " + i, version: "1", enabled: i !== 0,
    self_service: true, token_endpoint_auth_method: "client_secret_basic",
    redirect_uris: ["https://reports.example/callback"], scopes: ["openid"], claims: [],
  }));
  await page.route("**/api/account", route => route.fulfill({ json: { ...account, admin: true } }));
  await page.route("**/api/clients", route => route.fulfill({ json: { issuer: origin, clients } }));
  await page.route("**/api/admin/clients", route => route.fulfill({ json: { clients, keys: [] } }));
  await page.goto("/account/clients");
  await expect(page.getByRole("article")).toHaveCount(5);
  await expect(page.getByText("New client")).toHaveCount(0);
  await expect(page.getByRole("button", { name: "Rotate secret" })).toHaveCount(4);
  await expect(page.getByRole("button", { name: "Enable client" })).toHaveCount(0);

  await page.goto("/admin/clients");
  await page.getByText("Reports 0", { exact: true }).click();
  await page.getByText("Reports 1", { exact: true }).click();
  await expect(page.getByRole("button", { name: "Enable client" })).toBeVisible();
  await expect(page.getByRole("button", { name: "Disable client" })).toBeVisible();
  await expect(page.getByRole("button", { name: "Revoke authorizations" })).toHaveCount(2);
  await expect(page.getByRole("button", { name: "Rotate secret" })).toHaveCount(0);
  await expect(page.getByText("Edit registration")).toHaveCount(0);
});
