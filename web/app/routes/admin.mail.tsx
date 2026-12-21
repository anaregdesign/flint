import { Pager } from "~/components/shared/Pager";
import { Time } from "~/components/shared/Time";
import { mail } from "~/lib/client/infrastructure/api/administration";
import { field, readAdmin } from "~/lib/client/usecase/administration";
import { useLanguage } from "~/lib/client/usecase/localization";
import type { Route } from "./+types/admin.mail";

export function clientLoader({ request }: Route.ClientLoaderArgs) {
  return readAdmin(mail(request.signal));
}

export async function clientAction({ request }: Route.ClientActionArgs) {
  const cursor = field(await request.formData(), "cursor");
  return readAdmin(mail(request.signal, cursor));
}

export const shouldRevalidate = () => false;

const states = {
  pending: "Awaiting confirmation",
  "lookup-only": "Checking admission",
  accepted: "Accepted by Whistle",
  quarantined: "Quarantined",
} as const;

export default function Mail({ loaderData, actionData }: Route.ComponentProps) {
  const { t, pageTitle } = useLanguage();
  const data = actionData ?? loaderData;
  return (
    <>
      <title>{pageTitle(t("Pending mail"))}</title>
      <h1>{t("Pending mail")}</h1>
      <p>{t("Whistle acceptance confirms publication. SMTP delivery is a separate step.")}</p>
      <p>{t("Whistle operators can use the topic and publication ID to check delivery history, inspect the dead-letter queue and redrive messages.")}</p>
      {!data.items.length && <p>{t("No matching records on this page.")}</p>}
      <div>{data.items.map((item, index) =>
        <article key={item.publication ?? "unconfirmed-" + index} className="admin-record">
          <div className="admin-heading">
            <strong>{item.purpose}</strong>
            <span className={item.state === "quarantined" ? "danger" : ""}>{t(states[item.state])}</span>
          </div>
          <dl className="admin-details">
            <div><dt>Topic</dt><dd><code>{item.topic}</code></dd></div>
            {item.publication && <div><dt>Publication ID</dt><dd><code>{item.publication}</code></dd></div>}
            <div><dt>{t("Deadline")}</dt><dd><Time value={item.deadline} /></dd></div>
          </dl>
        </article>)}</div>
      <Pager first={!actionData} cursor={data.cursor} />
    </>
  );
}
