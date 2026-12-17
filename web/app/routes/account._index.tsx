import { useLanguage } from "~/lib/client/usecase/localization";
import { Form, Link, useOutletContext } from "react-router";
import { ArrowRight, BadgeCheck, Fingerprint, ShieldCheck } from "lucide-react";
import { Notice } from "~/components/shared/Notice";
import { Submit } from "~/components/shared/Submit";
import { changeEmail } from "~/lib/client/usecase/settings";
import type { Account } from "~/lib/client/infrastructure/api/account";
import type { Route } from "./+types/account._index";

export function clientAction({ request }: Route.ClientActionArgs) {
  return changeEmail(request);
}

export default function Overview({ actionData }: Route.ComponentProps) {
  const { t, pageTitle } = useLanguage();
  const user = useOutletContext<Account>();
  return (
    <>
      <title>{pageTitle(t("Your account"))}</title>
      <h1>{t("Your account")}</h1>
      <p className="identity"><BadgeCheck size={20} />{user.email}{user.admin && " · " + t("Administrator")}</p>
      <Link className="row" to="/account/passkeys">
        <Fingerprint size={23} />{t("Manage passkeys")} ({user.passkeys.length}) <ArrowRight size={18} />
      </Link>
      {user.admin && <Link className="row" to="/admin"><ShieldCheck size={23} />{t("Administration")} <ArrowRight size={18} /></Link>}
      <section className="stack">
        <h2>{t("Change email")}</h2>
        <p>{t("Verify with a passkey, then follow the link in your new inbox. We’ll notify your old address when it changes.")}</p>
        <Form method="post" className="stack">
          <label>{t("New email address")}
            <input required name="email" type="email" autoComplete="off" placeholder="you@example.com" />
          </label>
          <Notice feedback={actionData} />
          <Submit pending="Verifying…">{t("Verify and send link")}</Submit>
        </Form>
      </section>
      <section className="stack">
        <h2>{t("Account deletion")}</h2>
        <Link to="/account/apps">{t("Review connected apps")}</Link>
        <p>{t("Deleting this ID ends access across apps. Check older or disconnected apps too. Export your data and transfer ownership of articles and other work first.")}</p>
        <p>{t("Contact your {service} administrator to request deletion. Creating another account with this address will give you a new identity.")}</p>
      </section>
    </>
  );
}
