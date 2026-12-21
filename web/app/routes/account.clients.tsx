import { Form } from "react-router";
import { Blocks, Fingerprint } from "lucide-react";
import { ClientSecret } from "~/components/shared/ClientSecret";
import { ConfirmAction } from "~/components/shared/ConfirmAction";
import { Notice } from "~/components/shared/Notice";
import { Submit } from "~/components/shared/Submit";
import type { Client } from "~/lib/client/infrastructure/api/clients";
import { applications, manageApplication } from "~/lib/client/usecase/clients";
import { useLanguage } from "~/lib/client/usecase/localization";
import type { Route } from "./+types/account.clients";

export function clientLoader({ request }: Route.ClientLoaderArgs) {
  return applications(request.signal);
}

export function clientAction({ request }: Route.ClientActionArgs) {
  return manageApplication(request);
}

function Registration() {
  const { t } = useLanguage();
  return (
    <Form className="stack" method="post" autoComplete="off">
      <input type="hidden" name="action" value="create" />
      <label>{t("Client name")}
        <input name="name" required />
      </label>
      <label>{t("HTTPS callback URL")}
        <input name="callback" type="url" required placeholder="https://app.example/callback"
          spellCheck="false" autoCapitalize="none" />
      </label>
      <small>{t("Use a different host from the issuer. Omit queries and fragments. You cannot change the name or URL later.")}</small>
      <label className="control-check">
        <input name="control" type="checkbox" required />
        {t("I control this callback and it cannot redirect to arbitrary destinations.")}
      </label>
      <Submit intent="create" pending="Verifying…"><Fingerprint size={18} />{t("Verify and register")}</Submit>
    </Form>
  );
}

function Application({ client }: { client: Client }) {
  const { t } = useLanguage();
  const fields = { client_id: client.id, version: client.version };
  const target = client.name + " · " + client.id;
  return (
    <article className="security-entry">
      <div className="security-heading">
        <Blocks size={20} aria-hidden />
        <strong><bdi>{client.name}</bdi></strong>
        <small className={client.enabled ? "" : "warning"}>{t(client.enabled ? "Enabled" : "Disabled")}</small>
      </div>
      <dl className="client-settings">
        <div><dt>{t("Client ID")}</dt><dd><code>{client.id}</code></dd></div>
        <div><dt>{t("HTTPS callback URL")}</dt><dd><code>{client.redirects[0]}</code></dd></div>
      </dl>
      <div className="security-actions">
        {client.enabled && <ConfirmAction action="rotate" label="Rotate secret" target={target} fields={fields}
          explanation="Replace the secret and revoke outstanding codes and UserInfo tokens immediately. Update the secret on your server." />}
        <ConfirmAction action="revoke" label="Revoke authorizations" target={target} fields={fields}
          explanation="Invalidate outstanding flows, codes and UserInfo tokens for this client. Its enabled status stays the same." />
        {client.enabled && <ConfirmAction action="disable" label="Disable client" target={target} fields={fields} danger
          explanation="Stop sign-in and revoke codes and UserInfo tokens. Only an administrator can re-enable this application." />}
      </div>
    </article>
  );
}

export default function Clients({ loaderData: { issuer, clients }, actionData }: Route.ComponentProps) {
  const { t, pageTitle } = useLanguage();
  const discovery = issuer + "/.well-known/openid-configuration";
  return (
    <>
      <title>{pageTitle(t("Applications for developers"))}</title>
      <h1>{t("Applications for developers")}</h1>
      <p>{t("Add OpenID Connect sign-in to your web application. Keep the secret on your server. Never include it in browser or mobile code.")}</p>
      <dl className="client-settings">
        <div><dt>Issuer</dt><dd><code>{issuer}</code></dd></div>
        <div><dt>Discovery</dt><dd><a href={discovery} target="_blank" rel="noreferrer">{discovery}</a></dd></div>
        <div><dt>{t("Client authentication")}</dt><dd><code>client_secret_basic</code></dd></div>
        <div><dt>OAuth 2.0</dt><dd>Authorization Code + PKCE (S256)</dd></div>
        <div><dt>{t("Scopes")}</dt><dd><code>openid</code></dd></div>
      </dl>
      <Notice feedback={actionData} />
      {actionData?.secret && actionData.id && <ClientSecret id={actionData.id} secret={actionData.secret} />}
      <section className="security-entry">
        <small>{clients.length} / 5 · {t("Disabled applications count toward the limit.")}</small>
        {clients.length < 5 && <details key={clients.length} open={!clients.length}>
          <summary>{t("New client")}</summary>
          <Registration />
        </details>}
      </section>
      {clients.map(client => <Application key={client.id} client={client} />)}
    </>
  );
}
