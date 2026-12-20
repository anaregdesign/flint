import type { ShouldRevalidateFunctionArgs } from "react-router";
import { platformText } from "~/lib/client/usecase/platformText";
import { accessText, staffLabel } from "~/lib/client/usecase/accessText";
import { Form, Link, useOutletContext } from "react-router";
import { ArrowLeft } from "lucide-react";
import { AccountAction } from "~/components/administration/AccountAction";
import { Pager } from "~/components/shared/Pager";
import { Time } from "~/components/shared/Time";
import { Notice } from "~/components/shared/Notice";
import { details, manage } from "~/lib/client/usecase/administration";
import { useLanguage } from "~/lib/client/usecase/localization";
import type { Route } from "./+types/admin.users_.$id";

export function clientLoader({ request, params }: Route.ClientLoaderArgs) {
  return details(request.signal, params.id);
}

export function clientAction({ request, params }: Route.ClientActionArgs) {
  return manage(request, params.id);
}

export function shouldRevalidate({ formData, defaultShouldRevalidate }: ShouldRevalidateFunctionArgs) {
  return formData?.has("page") ? false : defaultShouldRevalidate;
}

export default function User({ loaderData, actionData }: Route.ComponentProps) {
  const { t, pageTitle, language } = useLanguage();
  const label = platformText(language);
  const { user } = loaderData;
  const delegation = staffLabel(user.staff, language);
  const sessions = actionData?.sessions ?? loaderData.sessions;
  const consents = actionData?.consents ?? loaderData.consents;
  const actor = useOutletContext<{ id: string; staff: string }>();
  const self = user.id === actor.id;
  const canEdit = !self && !actor.staff;
  return (
    <>
      <title>{pageTitle(t("User"))}</title>
      <Link className="back" to="/admin/users"><ArrowLeft size={16} />{t("View all users")}</Link>
      <h1 className="user-title"><bdi>{user.email}</bdi></h1>
      <code>{user.id}</code>
      <dl className="admin-details">
        <div><dt>{t("Status")}</dt><dd className={user.active ? "good" : "danger"}>{t(user.active ? "Active" : "Suspended")}</dd></div>
        <div><dt>{t("Role")}</dt><dd>{t(user.admin ? "Administrator" : "User")}{user.staff && <> · {delegation}</>}</dd></div>
        <div><dt>{t("Active sessions")}</dt><dd>{user.sessionCount ?? "—"}{user.partial && "+"}</dd></div>
      </dl>
      <Notice feedback={actionData?.feedback} />
      {canEdit && !user.admin && user.active && <details>
        <summary>{label("staff")} · {delegation}</summary>
        <Form method="post" className="stack">
          <label>{label("staff")}
            <select name="id" defaultValue={user.staff || "none"}>
              <option value="none">{label("none")}</option>
              <option value="support">{label("help")}</option>
              <option value="audit">{label("audit")}</option>
              <option value="clients">{label("clients")}</option>
            </select>
          </label>
          <small>{label("access")}</small>
          <button name="action" value="set-staff">{t("Verify and save")}</button>
        </Form>
      </details>}
      {self ? <p>{t("This is your account. Use your account settings for personal changes.")} <Link to="/account">{t("Account")}</Link></p>
        : canEdit && <div className="admin-actions">
            {user.active && <AccountAction action={user.admin ? "demote" : "promote"} target={user.email} />}
            <AccountAction action={user.active ? "suspend" : "reinstate"} target={user.email} />
            {user.active && <AccountAction action="revoke-all" target={user.email} />}
          </div>}
      <section>
        <h2>{t("Passkeys")}</h2>
        {user.passkeys.map(id => <div key={id} className="admin-row">
          <code className="long">{id}</code>
          {canEdit && user.passkeys.length > 1 && <AccountAction action="remove-key" id={id} target={user.email} />}
        </div>)}
        {canEdit && user.passkeys.length === 1 && <p>{t("The last passkey must stay registered. Suspend the account if it is compromised.")}</p>}
      </section>
      <section>
        <h2>{t("Sessions")}</h2>
        {!sessions.items.length && <p>{t("No active sessions on this page.")}</p>}
        {sessions.items.map(session => <article key={session.id} className="admin-record">
          <code>{session.id}</code> {session.current && <small>{t("Current session")}</small>}
          <dl className="admin-details">
            <div><dt>{t("Signed in")}</dt><dd><Time value={session.authTime} /></dd></div>
            <div><dt>{t("Last active")}</dt><dd><Time value={session.lastActivity} /></dd></div>
            <div><dt>{t("Expires")}</dt><dd><Time value={session.expires} /></dd></div>
          </dl>
          {canEdit && <AccountAction action="revoke-session" id={session.id} target={user.email} />}
        </article>)}
        <Pager first={!actionData?.sessions} cursor={sessions.cursor} filters={{ page: "sessions" }} />
      </section>
      <section>
        <h2>{t("Consents")}</h2>
        {!consents.items.length && <p>{t("No consents on this page.")}</p>}
        {consents.items.map(consent => <div key={consent.clientId} className="admin-row">
          <div className="long">{consent.clientId}<code>{consent.claims.join(", ")}</code></div>
          {canEdit && <AccountAction action="withdraw" id={consent.clientId} target={user.email} />}
        </div>)}
        <Pager first={!actionData?.consents} cursor={consents.cursor} filters={{ page: "consents" }} />
      </section>
      <section>
        <h2>{t("Recovery")}</h2>
        <p>{t(user.recovery ? "Pending" : "No pending recovery")}</p>
        {user.admin && <p>{t("Only an operator can verify administrator recovery.")}</p>}
        {user.staff && <p>{accessText[language].staffRecovery}</p>}
        {canEdit && user.recovery && <AccountAction action="cancel-recovery" target={user.email} />}
      </section>
      {canEdit && <section>
        <h2>{t("Permanent changes")}</h2>
        <p>{t("This permanently deletes the account. A new account with the same email will have a different identity.")}</p>
        <AccountAction action="delete" target={user.id} />
      </section>}
    </>
  );
}
