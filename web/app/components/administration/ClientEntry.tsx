import type { Client } from "~/lib/client/infrastructure/api/clients";
import { useLanguage } from "~/lib/client/usecase/localization";
import { ConfirmAction } from "../shared/ConfirmAction";
import { Registration } from "./Registration";

export function ClientEntry({ client }: { client: Client }) {
  const { t } = useLanguage();
  const fields = { client_id: client.id, version: client.version };
  return (
    <details>
      <summary><bdi>{client.name}</bdi> <code>{client.id}</code>
        <small className={client.enabled ? "good" : "danger"}>{t(client.enabled ? "Enabled" : "Disabled")}</small>
      </summary>
      <div className="stack">
        <dl className="admin-details">
          <div><dt>{t("Version")}</dt><dd>{client.version}</dd></div>
          <div><dt>{t("Owner")}</dt><dd>{client.selfService ? t("Self-service application") : client.owner}</dd></div>
          <div><dt>{t("Client authentication")}</dt><dd>{client.method}</dd></div>
          <div><dt>{t("Scopes")}</dt><dd>{client.scopes.join(", ")}</dd></div>
          <div><dt>{t("Claims")}</dt><dd>{client.claims.join(", ") || "—"}</dd></div>
        </dl>
        <div>{client.redirects.map(uri => <div key={uri}><code>{uri}</code></div>)}</div>
        <div className="admin-actions">
          <ConfirmAction fields={fields} target={client.id} action={client.enabled ? "disable" : "enable"}
            label={client.enabled ? "Disable client" : "Enable client"}
            explanation={client.enabled
              ? "Stop new authorizations and invalidate existing codes and UserInfo tokens. Enabling the client later will not restore them."
              : "Resume new authorization requests for this application."} />
          <ConfirmAction fields={fields} target={client.id} action="revoke" label="Revoke authorizations"
            explanation="Invalidate outstanding flows, codes and UserInfo tokens for this client. Its enabled status stays the same." />
          {!client.selfService && client.method === "client_secret_basic" && <ConfirmAction fields={fields} target={client.id}
            action="rotate" label="Rotate secret"
            explanation="Immediately replace the current client secret. The replacement is shown only once." />}
        </div>
        {!client.selfService && <details key={client.version}>
          <summary>{t("Edit registration")}</summary>
          <Registration client={client} />
        </details>}
      </div>
    </details>
  );
}
