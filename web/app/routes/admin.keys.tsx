import { Time } from "~/components/administration/Time";
import { inventory } from "~/lib/client/infrastructure/api/clients";
import { readAdmin } from "~/lib/client/usecase/administration";
import { useLanguage } from "~/lib/client/usecase/localization";
import type { Route } from "./+types/admin.keys";

export async function clientLoader({ request }: Route.ClientLoaderArgs) {
  return (await readAdmin(inventory(request.signal))).keys;
}

export default function Keys({ loaderData }: Route.ComponentProps) {
  const { t, pageTitle } = useLanguage();
  return (
    <>
      <title>{pageTitle(t("Signing keys"))}</title>
      <h1>{t("Signing keys")}</h1>
      <p>{t("Issuer signing keys are rotated by the operator. Only public key metadata is shown here.")}</p>
      {!loaderData.length && <p>{t("No matching records on this page.")}</p>}
      <div>{loaderData.map(key =>
        <article key={key.id} className="admin-record">
          <div className="admin-heading">
            <strong>{key.id}</strong><span className={key.active ? "good" : ""}>{t(key.active ? "Active" : "Retained")}</span>
          </div>
          <dl className="admin-details">
            <div><dt>{t("Algorithm")}</dt><dd>{key.alg}</dd></div>
            <div><dt>{t("Keep until at least")}</dt><dd><Time value={key.keepUntil} /></dd></div>
          </dl>
        </article>)}</div>
    </>
  );
}
