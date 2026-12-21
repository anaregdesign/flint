import { useCenterText } from "~/lib/client/usecase/centerText";
import { useLanguage } from "~/lib/client/usecase/localization";
import { Form } from "react-router";
import { AccessWindow } from "~/components/account/AccessWindow";
import { ConfirmAction } from "~/components/shared/ConfirmAction";
import { Permissions } from "~/components/shared/Permissions";
import { Submit } from "~/components/shared/Submit";
import { Notice } from "~/components/shared/Notice";
import { connections } from "~/lib/client/infrastructure/api/account";
import { manageConnection } from "~/lib/client/usecase/settings";
import type { Route } from "./+types/account.apps";

export function clientLoader({ request }: Route.ClientLoaderArgs) {
  return connections(request.signal);
}

export function clientAction({ request }: Route.ClientActionArgs) {
  return manageConnection(request);
}

export default function Apps({ loaderData: clients, actionData }: Route.ComponentProps) {
  const label = useCenterText();
  const { t, pageTitle } = useLanguage();
  return (
    <>
      <title>{pageTitle(t("Connected apps"))}</title>
      <h1>{t("Connected apps")}</h1>
      <p>{t("These apps use your ID for sign-in. To leave an app or manage your posts, contact that app.")}</p>
      <p>{t("Withdraw permission to stop sharing personal details while keeping sign-in. Apps may keep information already received.")}</p>
      <Notice feedback={actionData} />
      {!clients.length && <p>{t("No connected apps.")}</p>}
      {clients.map((client) => (
        <section key={client.id} className="security-entry">
          <h2><bdi>{client.name}</bdi></h2>
          <small>{t("Client ID")} <bdi>{client.id}</bdi></small>
          {client.origin && <small className="warning">{t("Unverified app")} · <code dir="ltr">{client.origin}</code></small>}
          {client.management && <a href={client.management} rel="noreferrer">{label("manage")}</a>}
          {client.support && <a href={client.support} rel="noreferrer">{label("help")}</a>}
          {client.claims.length ? <Form method="post" className="stack" key={client.claims.join(",")}>
            <input type="hidden" name="action" value="withdraw-claims" />
            <input type="hidden" name="client_id" value={client.id} />
            <small>{label("withdraw")}</small>
            <Permissions claims={client.claims} choose="withdraw" />
            <Submit pending="Withdrawing…" className="secondary">{label("selected")}</Submit>
          </Form> : <p>{t("Account identifier only")}</p>}
          <div className="security-actions">
            {!!client.claims.length && <Form method="post">
              <input type="hidden" name="action" value="withdraw" />
              <Submit name="client_id" value={client.id} intent="withdraw" pending="Withdrawing…" className="secondary">
                {t("Withdraw access")}
              </Submit>
            </Form>}
            <ConfirmAction action="disconnect" label="Disconnect" target={client.name + " · " + client.id}
              fields={{ client_id: client.id }} danger
              explanation="This stops sign-in access for this app. To reconnect, sign in there and approve the connection. Check other sign-in options with the app before continuing.">
              <AccessWindow />
            </ConfirmAction>
          </div>
        </section>
      ))}
      <small>{t("Disconnected apps are no longer listed. Each app keeps its own membership records.")}</small>
    </>
  );
}
