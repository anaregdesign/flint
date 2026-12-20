import { Link, useOutletContext, type ShouldRevalidateFunctionArgs } from "react-router";
import { Monitor } from "lucide-react";
import { AccessWindow } from "~/components/account/AccessWindow";
import { ConfirmAction } from "~/components/shared/ConfirmAction";
import { Notice } from "~/components/shared/Notice";
import { Pager } from "~/components/shared/Pager";
import { Time } from "~/components/shared/Time";
import type { Account } from "~/lib/client/infrastructure/api/account";
import { useLanguage } from "~/lib/client/usecase/localization";
import { manageSessions, sessions } from "~/lib/client/usecase/settings";
import type { Route } from "./+types/account.sessions";

export function clientLoader({ request }: Route.ClientLoaderArgs) {
  return sessions(request.signal);
}

export function clientAction({ request }: Route.ClientActionArgs) {
  return manageSessions(request);
}

export function shouldRevalidate({ formData, defaultShouldRevalidate }: ShouldRevalidateFunctionArgs) {
  return formData?.has("cursor") ? false : defaultShouldRevalidate;
}

export default function Sessions({ loaderData, actionData }: Route.ComponentProps) {
  const { t, pageTitle } = useLanguage();
  const { email } = useOutletContext<Account>();
  const page = actionData?.page ?? loaderData;
  return (
    <>
      <title>{pageTitle(t("Sessions"))}</title>
      <h1>{t("Sessions")}</h1>
      <p>{t("Ending one session signs that browser out of {service}. Sign out of each app separately.")}</p>
      <Notice feedback={actionData?.feedback} />
      {!page.items.length && <p>{t("No active sessions on this page.")}</p>}
      {page.items.map(session => <article className="security-entry" key={session.id}>
        <div className="security-heading">
          <Monitor size={21} aria-hidden />
          <strong>{t(session.current ? "Current session" : "Other session")}</strong>
          <code>{session.id.length > 12 ? "…" + session.id.slice(-12) : session.id}</code>
        </div>
        <dl className="session-timing">
          <div><dt>{t("Signed in")}</dt><dd><Time value={session.authTime} /></dd></div>
          <div><dt>{t("Last active")}</dt><dd><Time value={session.lastActivity} /></dd></div>
          <div><dt>{t("Expires")}</dt><dd><Time value={session.expires} /></dd></div>
        </dl>
        {session.current ? <Link to="/logout">{t("Sign out of this session")}</Link> :
          <ConfirmAction action="revoke-session" label="End session" target={session.id}
            explanation="End this session only. Other sessions and issued tokens keep their original lifetimes."
            fields={{ id: session.id }} danger>
            <Time value={session.authTime} />
          </ConfirmAction>}
      </article>)}
      <Pager cursor={page.cursor} first={!actionData?.page} />
      <section className="stack" id="all">
        <h2>{t("Sign out on all devices")}</h2>
        <p>{t("Lost a passkey? Remove it as lost to prevent another sign-in.")} <Link to="/account/passkeys">{t("Manage passkeys")}</Link></p>
        <ConfirmAction action="revoke-all" label="End all sessions" target={email} danger
          explanation="Sign out of every {service} session, including this one. Your passkeys will still work.">
          <AccessWindow />
        </ConfirmAction>
      </section>
    </>
  );
}
