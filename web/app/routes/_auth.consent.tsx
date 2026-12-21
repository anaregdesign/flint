import { useCallback, useState } from "react";
import { Destination } from "~/components/authentication/AppContext";
import { AccountCenter } from "~/components/account/AccountCenter";
import { useCenterText } from "~/lib/client/usecase/centerText";
import { LocalizedDetail } from "~/components/shared/LocalizedDetail";
import { useLanguage } from "~/lib/client/usecase/localization";
import { Form, Link } from "react-router";
import { ArrowRight } from "lucide-react";
import { Notice } from "~/components/shared/Notice";
import { Submit } from "~/components/shared/Submit";
import { Permissions } from "~/components/shared/Permissions";
import { requestDetails } from "~/lib/client/infrastructure/api/account";
import { consent, restart } from "~/lib/client/usecase/authentication";
import type { Route } from "./+types/_auth.consent";

export async function clientLoader({ request, url }: Route.ClientLoaderArgs) {
  const flow = url.searchParams.get("flow");
  if (!flow) return null;
  return requestDetails(flow, request.signal).catch(() => null);
}

export function clientAction({ request, url }: Route.ClientActionArgs) {
  return consent(request, url.searchParams.get("flow"));
}

export default function Consent({ loaderData: app, actionData }: Route.ComponentProps) {
  const { t, pageTitle } = useLanguage();
  const label = useCenterText();
  const [accepted, setAccepted] = useState(false);
  const enable = useCallback(() => setAccepted(true), []);
  if (!app) return (
    <>
      <title>{pageTitle(t("Request unavailable"))}</title>
      <h1>{t("Request unavailable")}</h1>
      <p role="alert">{t(restart)}</p>
      <Link to="/account">{t("Go to your account")}</Link>
    </>
  );
  return (
    <>
      <title>{pageTitle(t("Approve access"))}</title>
      <h1><LocalizedDetail message="Sign in to {value}?"><bdi>{app.name}</bdi></LocalizedDetail></h1>
      <Destination app={app} />
      <p><LocalizedDetail message={app.claims.length
        ? "Continue as {value}. This app will receive your account identifier and the following details when available."
        : "Continue as {value}. This app will receive your account identifier."}>
        <strong>{app.email}</strong>
      </LocalizedDetail></p>
      <p>{t("Every app you connect to {service} receives the same ID. Apps can compare it to recognize your account across services.")}</p>
      {app.resource && <p>{label("resource")} <code>{app.resource}</code></p>}
      {app.scopes.includes("offline_access") && <p>{label("offline")}</p>}
      {app.termsAccount && <AccountCenter account={app.termsAccount} onAccept={enable} />}
      <p>{t("Approval connects this app for sign-in. Joining the app is a separate decision.")}</p>
      <small>{t("Client ID")} <bdi>{app.id}</bdi><br />{t("Scopes")} <bdi>{app.scopes.join(", ")}</bdi></small>
      <Form method="post" className="stack">
        {!!app.claims.length && <small>{label("choose")}</small>}
        <Permissions claims={app.claims} choose="allow" />
        <Notice feedback={actionData} />
        <Submit name="answer" value="allow" disabled={!!app.termsAccount && !accepted} pending="Approving…">{t("Allow and continue")} <ArrowRight size={18} /></Submit>
        <Submit name="answer" value="deny" pending="Declining…" className="secondary">{t("Deny access")}</Submit>
      </Form>
    </>
  );
}
