import { ClientEntry } from "~/components/administration/ClientEntry";
import { Registration } from "~/components/administration/Registration";
import { ClientSecret } from "~/components/administration/ClientSecret";
import { Notice } from "~/components/shared/Notice";
import { inventory } from "~/lib/client/infrastructure/api/clients";
import { readAdmin } from "~/lib/client/usecase/administration";
import { saveClient } from "~/lib/client/usecase/clients";
import { useLanguage } from "~/lib/client/usecase/localization";
import type { Route } from "./+types/admin.clients";

export async function clientLoader({ request }: Route.ClientLoaderArgs) {
  return (await readAdmin(inventory(request.signal))).clients;
}

export function clientAction({ request }: Route.ClientActionArgs) {
  return saveClient(request);
}

export default function Clients({ loaderData, actionData }: Route.ComponentProps) {
  const { t, pageTitle } = useLanguage();
  return (
    <>
      <title>{pageTitle(t("Clients"))}</title>
      <h1>{t("Clients")}</h1>
      <Notice feedback={actionData} />
      {actionData?.secret && actionData.id && <ClientSecret id={actionData.id} secret={actionData.secret} />}
      <details key={loaderData.length}>
        <summary>{t("New client")}</summary>
        <Registration />
      </details>
      {!loaderData.length && <p>{t("No matching records on this page.")}</p>}
      <div>{loaderData.map(client => <ClientEntry key={client.id} client={client} />)}</div>
    </>
  );
}
