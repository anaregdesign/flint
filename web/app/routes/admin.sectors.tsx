import { inventory } from "~/lib/client/infrastructure/api/clients";
import { readAdmin } from "~/lib/client/usecase/administration";
import { useLanguage } from "~/lib/client/usecase/localization";
import type { Route } from "./+types/admin.sectors";

export async function clientLoader({ request }: Route.ClientLoaderArgs) {
  const { clients } = await readAdmin(inventory(request.signal));
  const sectors = new Map<string, typeof clients>();
  for (const client of clients) {
    if (!sectors.has(client.sector)) sectors.set(client.sector, []);
    sectors.get(client.sector)!.push(client);
  }
  return [...sectors.entries()];
}

export default function Sectors({ loaderData }: Route.ComponentProps) {
  const { t, pageTitle } = useLanguage();
  return (
    <>
      <title>{pageTitle(t("Sectors"))}</title>
      <h1>{t("Sectors")}</h1>
      <p>{t("Clients in a sector share a pairwise subject identifier. Ownership stays fixed even when a client is disabled.")}</p>
      {!loaderData.length && <p>{t("No matching records on this page.")}</p>}
      {loaderData.map(([sector, clients]) =>
        <section key={sector}>
          <h2><bdi>{sector}</bdi></h2>
          <p>{t("Owner")} <code>{clients[0].owner}</code></p>
          <div>{clients.map(client =>
            <div key={client.id} className="admin-row">
              <div className="long"><bdi>{client.name}</bdi><code>{client.id}</code></div>
              <span className={client.enabled ? "good" : "danger"}>{t(client.enabled ? "Enabled" : "Disabled")}</span>
            </div>)}</div>
        </section>)}
    </>
  );
}
