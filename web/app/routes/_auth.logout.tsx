import { Form, Link } from "react-router";
import { LogOut } from "lucide-react";
import { Submit } from "~/components/shared/Submit";
import { Notice } from "~/components/shared/Notice";
import { signOut } from "~/lib/client/usecase/authentication";
import type { Route } from "./+types/_auth.logout";

export function clientAction({ request }: Route.ClientActionArgs) {
  return signOut(request.signal);
}

export default function Logout({ actionData }: Route.ComponentProps) {
  if (actionData?.message) return (
    <>
      <title>Signed out · Flint</title>
      <h1>Signed out</h1>
      <p role="status">{actionData.message} If you’re on a shared device, remember to sign out of each connected app too.</p>
      <Link className="button" to="/login">Back to sign in</Link>
    </>
  );
  return (
    <>
      <title>Sign out · Flint</title>
      <h1>Sign out of Flint?</h1>
      <p>This ends your Flint session in this browser. Sign out of connected apps separately.</p>
      <Form method="post" className="stack">
        <Notice feedback={actionData} />
        <Submit pending="Signing out…"><LogOut size={19} />Sign out</Submit>
        <Link className="button secondary" to="/account">Cancel</Link>
      </Form>
    </>
  );
}
