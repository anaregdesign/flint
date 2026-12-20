import { ServiceOptions } from "./ServiceOptions";
import { platformText } from "~/lib/client/usecase/platformText";
import { useState } from "react";
import { Form } from "react-router";
import { Fingerprint } from "lucide-react";
import { Submit } from "~/components/shared/Submit";
import type { Client } from "~/lib/client/infrastructure/api/clients";
import { scopes } from "~/lib/client/usecase/clients";
import { useLanguage } from "~/lib/client/usecase/localization";

export function Registration({ client }: { client?: Client }) {
  const { t, language } = useLanguage();
  const [method, setMethod] = useState(client?.method ?? "client_secret_basic");
  const [selected, setSelected] = useState(client?.scopes ?? []);
  return (
    <Form method="post" className="stack" autoComplete="off">
      <input type="hidden" name="action" value={client ? "edit" : "create"} />
      <input type="hidden" name="version" value={client?.version ?? ""} />
      <div className="admin-fields">
        <label>{t("Client ID")}
          <input name="client_id" required readOnly={!!client} defaultValue={client?.id}
            maxLength={128} pattern="[a-zA-Z0-9._~\-]+" spellCheck="false" />
        </label>
        <label>{t("Client name")}
          <input name="name" required defaultValue={client?.name} />
        </label>
      </div>
      <label>{t("HTTPS callback URLs, one per line")}
        <textarea name="redirects" required spellCheck="false" defaultValue={client?.redirects.join("\n")} />
      </label>
      <div className="admin-fields">
        <label>{t("Sector owner")}
          <input name="owner" required readOnly={!!client} defaultValue={client?.owner}
            maxLength={128} pattern="[a-zA-Z0-9._~\-]+" spellCheck="false" />
        </label>
        <label>{t("Sector manifest URL (optional)")}
          <input name="manifest" type="url" pattern="https://.+" defaultValue={client?.manifest} />
        </label>
      </div>
      <small>{t("A manifest is required for multiple callback hosts. The sector and owner cannot change after approval.")}</small>
      <fieldset className="stack">
        <legend>{t("Scopes")} / {t("Claims")}</legend>
        <div className="admin-checks">
          <label><input type="checkbox" checked disabled />openid</label>
          {Object.keys(scopes).map(scope => <label key={scope}>
            <input type="checkbox" name="scope" value={scope} checked={selected.includes(scope)}
              onChange={e => setSelected(e.target.checked ? [...selected, scope] : selected.filter(s => s !== scope))} />
            {scope}
          </label>)}
        </div>
        {Object.entries(scopes).map(([scope, claims]) => selected.includes(scope) &&
          <fieldset key={scope} className="admin-checks">
            <legend>{scope}</legend>
            {claims.map(claim => <label key={claim}>
              <input type="checkbox" name="claim" value={claim} defaultChecked={client?.claims.includes(claim)} />{claim}
            </label>)}
          </fieldset>)}
        <div className="admin-checks">
          <label><input type="checkbox" name="firstParty" defaultChecked={client?.firstParty} />{t("First-party client")}</label>
          <small>{t("This identifies an app run by your organization. Sharing personal details still requires consent.")}</small>
        </div>
      </fieldset>
      <label>{t("Client authentication")}
        <select name="method" value={method} onChange={e => setMethod(e.target.value)}>
          <option value="client_secret_basic" disabled={client?.method === "none"}>client_secret_basic</option>
          <option value="private_key_jwt" disabled={client?.method === "none"}>private_key_jwt</option>
          <option value="none" disabled={!!client && client.method !== "none"}>{platformText(language)("native")} (none)</option>
        </select>
      </label>
      <ServiceOptions client={client} />
      {method === "private_key_jwt" && <label>{t("Public RSA JWKS")}
        <textarea name="jwks" spellCheck="false" required defaultValue={client?.jwks && JSON.stringify(client.jwks, null, 2)} />
        <small>{t("Paste only public RS256 keys with a unique kid. Never enter a private key.")}</small>
      </label>}
      <div className="admin-checks">
        <label><input type="checkbox" required name="approved" />
          {t("I verified control of the sector and callbacks, ownership and requested permissions.")}
        </label>
      </div>
      <p>{t("Verify with your own passkey to confirm this change.")}</p>
      <Submit pending="Verifying…"><Fingerprint size={18} />{t(client ? "Verify and save" : "Verify and register")}</Submit>
    </Form>
  );
}
