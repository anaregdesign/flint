import { Form } from "react-router";
import { Permissions } from "~/components/shared/Permissions";
import { Submit } from "~/components/shared/Submit";
import { Notice } from "~/components/shared/Notice";
import { connections } from "~/lib/client/infrastructure/api/account";
import { withdraw } from "~/lib/client/usecase/settings";
import type { Route } from "./+types/account.apps";

export function clientLoader({ request }: Route.ClientLoaderArgs) {
  return connections(request.signal);
}

export function clientAction({ request }: Route.ClientActionArgs) {
  return withdraw(request);
}

export default function Apps({ loaderData: clients, actionData }: Route.ComponentProps) {
  return (
    <>
      <title>Connected apps · Flint</title>
      <h1>Connected apps</h1>
      <p>Withdrawing access stops future sharing of these details. Apps may keep information already received.</p>
      <Notice feedback={actionData} />
      {!clients.length && <p>You haven’t shared personal details with any apps.</p>}
      {clients.map((client) => (
        <section key={client.id} className="stack">
          <h2><bdi>{client.name}</bdi></h2>
          <small>Client ID <bdi>{client.id}</bdi></small>
          <Permissions claims={client.claims} />
          <Form method="post">
            <Submit name="client_id" value={client.id} pending="Withdrawing…" className="secondary danger">
              Withdraw access
            </Submit>
          </Form>
        </section>
      ))}
    </>
  );
}
