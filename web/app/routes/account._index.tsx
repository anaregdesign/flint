import { Form, Link, useOutletContext } from "react-router";
import { ArrowRight, BadgeCheck, Fingerprint } from "lucide-react";
import { Notice } from "~/components/shared/Notice";
import { Submit } from "~/components/shared/Submit";
import { changeEmail } from "~/lib/client/usecase/settings";
import type { Account } from "~/lib/client/infrastructure/api/account";
import type { Route } from "./+types/account._index";

export function clientAction({ request }: Route.ClientActionArgs) {
  return changeEmail(request);
}

export default function Overview({ actionData }: Route.ComponentProps) {
  const user = useOutletContext<Account>();
  return (
    <>
      <title>Your account · Flint</title>
      <h1>Your account</h1>
      <p className="identity"><BadgeCheck size={20} />{user.email}{user.admin && " · Administrator"}</p>
      <Link className="row" to="/account/passkeys">
        <Fingerprint size={23} />Manage passkeys ({user.passkeys.length}) <ArrowRight size={18} />
      </Link>
      <section className="stack">
        <h2>Change email</h2>
        <p>Verify with a passkey, then follow the link in your new inbox. We’ll notify your old address when it changes.</p>
        <Form method="post" className="stack">
          <label>New email address
            <input required name="email" type="email" autoComplete="off" placeholder="you@example.com" />
          </label>
          <Notice feedback={actionData} />
          <Submit pending="Verifying…">Verify and send link</Submit>
        </Form>
      </section>
      <section className="stack">
        <h2>Account deletion</h2>
        <p>Contact your Flint operator to request deletion. Creating another account with this address will give you a new identity.</p>
      </section>
    </>
  );
}
