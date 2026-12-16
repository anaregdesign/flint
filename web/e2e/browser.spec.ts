import { test, expect, type Page } from "@playwright/test";
import { basename } from "node:path";

const origin = "https://localhost:48572";
const client = { client_id: "journal", client_name: "Field notes", claims: ["email", "nickname"] };
const account = {
  id: "a1", email: "mika@example.net", admin: false, profile: {},
  passkeys: [{ id: "firstcredential" }, { id: "secondcredential" }],
};

// Exercise the production bundle. Only its browser API responses are stubbed.
test.beforeEach(async ({ page }) => {
  await page.route(origin + "/**", async (route) => {
    const { pathname } = new URL(route.request().url());
    if (pathname.startsWith("/api/")) {
      const fixtures: Record<string, object> = {
        "/api/account": account,
        "/api/appearance": { display_name: "Anareg ID", theme: "night", version: "initial" },
        "/api/consents": { clients: [client] },
        "/api/consent": { ...client, scopes: ["openid", "email", "profile"], email: account.email },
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

test("sign-in, keyboard help and narrow deep links", async ({ page }, testInfo) => {
  await page.goto("/login");
  await expect(page.getByRole("button", { name: "Sign in with a passkey" })).toBeVisible();
  await fits(page);
  await page.screenshot({ path: testInfo.outputPath("login.png") });
  await page.getByRole("button", { name: "Help" }).press("Enter");
  await expect(page.getByRole("dialog")).toBeVisible();
  await page.keyboard.press("Escape");
  await expect(page.getByRole("dialog")).toBeHidden();
  await expect(page.getByRole("button", { name: "Help" })).toBeFocused();
  await page.setViewportSize({ width: 320, height: 650 });
  for (const path of ["/login", "/signup", "/recovery", "/verify-email", "/account", "/account/apps",
    "/account/profile", "/account/passkeys", "/consent?flow=f", "/logout"]) {
    await page.goto(path);
    await expect(page.locator("h1")).toBeVisible();
    await expect(page.getByText("Page unavailable")).toHaveCount(0);
    await fits(page);
    if (path === "/login" || path === "/account/profile") {
      await page.screenshot({ path: testInfo.outputPath(basename(path) + "-narrow.png"), fullPage: true });
    }
  }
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
    await route.fulfill({ status: attempts === 1 ? 429 : 200, json: {} });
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
    await expect(page.getByText("Email address")).toBeVisible();
    await expect(page.getByText(account.email)).toBeVisible();
    await page.getByRole("button", { name: allow ? "Allow and continue" : "Deny access" }).click();
    await expect(page).toHaveURL("https://journal.example/finish");
  });
}

test("withdraw an app's consent and revalidate the empty list", async ({ page }) => {
  let withdrawn = false;
  await page.route("**/api/consents", (route) =>
    route.fulfill({ json: { clients: withdrawn ? [] : [client] } }));
  await page.route("**/api/withdraw", async (route) => {
    expect(route.request().postDataJSON()).toEqual({ client_id: "journal" });
    withdrawn = true;
    await route.fulfill({ json: {} });
  });
  await page.goto("/account/apps");
  await page.getByRole("button", { name: "Withdraw access" }).click();
  await expect(page.getByText(/haven’t shared/)).toBeVisible();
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
  let theme = "night";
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
  await field.fill("🌸".repeat(64));
  await expect(save).toBeEnabled();
  await page.getByRole("radio", { name: "桜" }).check();
  await expect(page.locator("figure [data-theme]")).toHaveAttribute("data-theme", "sakura");
  await page.getByRole("button", { name: "変更を取り消す" }).click();
  await expect(field).toHaveValue(publicName);
  await expect(page.getByRole("radio", { name: "夜景" })).toBeChecked();
  await expect(save).toBeDisabled();
  const colors = new Set<string>();
  for (theme of ["night", "dawn", "harbor", "sakura"]) {
    await page.goto("/login");
    await expect(page).toHaveTitle("ログイン · " + publicName);
    await expect(page.locator("html")).toHaveAttribute("data-theme", theme);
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
  expect(colors.size).toBe(4);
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
  await expect(page.locator("html")).toHaveAttribute("data-theme", "night");
  await expect(page.locator(".brand")).toHaveText("localhost:48572");
});

test("choose and forget a local email without exposing it to other requests", async ({ page }, testInfo) => {
  await page.route("**/api/language", route => route.fulfill({ json: { language: "ja" } }));
  const emails = ["mika@example.net", "sora@example.net", "yui@example.net", "aki@example.net",
    "u".repeat(64) + "@example.net", "beyond-the-limit@example.net"];
  await page.goto("/login");
  await page.evaluate(list => localStorage.setItem("flint.loginEmails", JSON.stringify(list)), emails);
  const requests: string[] = [];
  page.on("request", req => requests.push(req.url()));
  const sent: object[] = [];
  await page.route("**/api/passkeys/begin", async route => {
    sent.push(route.request().postDataJSON());
    await route.fulfill({ status: 401, json: {} });
  });
  await page.goto("/login?flow=original&select=1");
  const field = page.getByLabel("メールアドレス（任意）");
  await expect(field).toHaveValue("");
  await expect(field.locator("option")).toHaveCount(6);
  await field.selectOption(emails[1]);
  await expect(page.getByRole("checkbox")).toHaveCount(0);
  await fits(page);
  await page.screenshot({ path: testInfo.outputPath("choose-email.png") });
  expect(sent).toHaveLength(0);
  const submit = page.getByRole("button", { name: "パスキーでログイン" });
  await submit.click();
  await expect(page.getByRole("alert")).toContainText("メールアドレスを確認");
  expect(sent).toEqual([{ mode: "login", email: emails[1] }]);
  await expect(page).toHaveURL("/login?flow=original&select=1");
  await page.setViewportSize({ width: 320, height: 670 });
  await field.selectOption(emails[4]);
  await fits(page);
  await page.getByRole("button", { name: "候補から削除" }).click();
  await expect(field).toHaveValue("");
  await page.getByRole("button", { name: "別のメールアドレスを入力" }).click();
  await expect(page.getByRole("checkbox")).not.toBeChecked();
  await field.fill("unverified@example.net");
  await page.getByRole("checkbox").check();
  await submit.click();
  await expect.poll(() => sent.length).toBe(2);
  await page.getByRole("button", { name: "保存済みのアドレスから選択" }).click();
  expect(await page.evaluate(() => JSON.parse(localStorage.getItem("flint.loginEmails")!))).toEqual(emails.slice(0, 4));
  expect(requests.every(url => !url.includes("@") && !url.includes("%40"))).toBeTruthy();
  await page.reload();
  await expect(field.locator("option")).toHaveCount(5);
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
  await expect(page.getByRole("checkbox")).not.toBeChecked();
  await page.getByRole("button", { name: "Sign in with a passkey" }).click();
  await expect(page.getByRole("alert")).toContainText("Try another passkey");
  expect(sent).toEqual([{ mode: "login" }]);
});

test("Spanish and French cover setup, consent, errors and administration without losing the flow", async ({ page }) => {
  await page.setViewportSize({ width: 320, height: 650 });
  await page.goto("/login?flow=f");
  await page.getByRole("combobox", { name: "Display language" }).selectOption("es");
  await expect(page.locator("html")).toHaveAttribute("lang", "es");
  await expect(page.getByText("Inicia sesión en Anareg ID", { exact: false })).toBeVisible();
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
  await expect(client).toHaveValue("keep");
  await expect(ca).toHaveValue("");
  await expect(save).toBeEnabled();
  await page.screenshot({ path: testInfo.outputPath("mail-settings.png"), fullPage: true });
  await page.setViewportSize({ width: 320, height: 680 });
  for (const lang of ["ja", "fr", "es", "en"]) {
    await page.locator("select[data-language]").selectOption(lang);
    await expect(page.locator("html")).toHaveAttribute("lang", lang);
    await fits(page);
  }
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
  await page.getByLabel("New SMTP password").fill("discard-on-preset");
  await page.locator("input[name=client_key_pem]").setInputFiles({
    name: "key.pem", mimeType: "text/plain", buffer: Buffer.from("discard-on-preset"),
  });
  await fits(page);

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
  await page.getByLabel("New SMTP password").fill("discard-on-host-change");
  await page.getByLabel("SMTP host").fill("different.example.org");
  await expect(page.getByLabel("New SMTP password")).toHaveValue("");
  await fits(page);
});
