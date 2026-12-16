import { Form } from "react-router";
import { Search } from "lucide-react";
import { Pager } from "~/components/administration/Pager";
import { Time } from "~/components/administration/Time";
import { Submit } from "~/components/shared/Submit";
import { events } from "~/lib/client/usecase/administration";
import { useLanguage } from "~/lib/client/usecase/localization";
import type { Route } from "./+types/admin.audit";

export function clientLoader({ request }: Route.ClientLoaderArgs) {
  return events(request.signal);
}

export async function clientAction({ request }: Route.ClientActionArgs) {
  return events(request.signal, await request.formData());
}

export const shouldRevalidate = () => false;

export default function Audit({ loaderData, actionData }: Route.ComponentProps) {
  const { t, pageTitle } = useLanguage();
  const data = actionData ?? loaderData;
  return (
    <>
      <title>{pageTitle(t("Audit log"))}</title>
      <h1>{t("Audit log")}</h1>
      <Form method="post" autoComplete="off" className="admin-filters">
        <label>{t("Actor")}<input name="actor" defaultValue={data.filters.actor} /></label>
        <label>{t("Target")}<input name="target" defaultValue={data.filters.target} /></label>
        <label>{t("Action")}<input name="action" defaultValue={data.filters.action} /></label>
        <Submit pending="Loading…"><Search size={17} />{t("Search")}</Submit>
      </Form>
      {!data.items.length && <p>{t("No matching records on this page.")}</p>}
      <div>{data.items.map((event, index) =>
        <article className="admin-record" key={index}>
          <div className="admin-heading"><strong>{event.action}</strong><Time value={event.time} /></div>
          <dl className="admin-details">
            <div><dt>{t("Actor")}</dt><dd><code>{event.actor ?? "—"}</code></dd></div>
            <div><dt>{t("Target")}</dt><dd><code>{event.target ?? "—"}</code></dd></div>
            <div><dt>{t("Outcome")}</dt><dd>{event.outcome ?? "—"}</dd></div>
          </dl>
        </article>)}</div>
      <Pager cursor={data.cursor} first={data.first} filters={data.filters} />
    </>
  );
}
