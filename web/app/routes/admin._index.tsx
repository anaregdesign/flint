import { Form, Link } from "react-router";
import { ArrowUpRight, Database, RefreshCw } from "lucide-react";
import { Submit } from "~/components/shared/Submit";
import { useLanguage } from "~/lib/client/usecase/localization";
import { dashboard, field } from "~/lib/client/usecase/administration";
import type { Route } from "./+types/admin._index";

export function clientLoader({ request }: Route.ClientLoaderArgs) {
  return dashboard(request.signal);
}

export async function clientAction({ request }: Route.ClientActionArgs) {
  return dashboard(request.signal, field(await request.formData(), "cursor"));
}

export const shouldRevalidate = () => false;

export default function Overview({ loaderData, actionData }: Route.ComponentProps) {
  const { t, pageTitle, language } = useLanguage();
  const data = actionData ?? loaderData;
  const metrics = [
    ["Active users", data.active, "users"], ["Suspended users", data.suspended, "users"],
    ["Active sessions", data.sessions, "users"], ["Registered clients", data.clients, "clients"],
    ["Enabled clients", data.enabled, "clients"], ["Pending mail", data.pending, "mail"],
    ["Failed deliveries", data.failed, "mail"], ["Longest delay (seconds)", data.delay, "mail"],
  ] as const;
  const counters = [
    ["Successful sign-ins", data.success], ["Failed sign-ins", data.failure],
    ["Rate limited", data.limited], ["Mail failures", data.mailFailures],
  ] as const;
  return (
    <>
      <title>{pageTitle(t("Overview"))}</title>
      <div className="admin-heading">
        <h1>{t("Overview")}</h1>
        <Form method="post"><Submit className="plain" name="cursor" value="" pending="Loading…">
          <RefreshCw size={16} />{t("Refresh")}
        </Submit></Form>
      </div>
      <Link className="admin-state" to="/admin/system"><Database size={18} />
        Flashlight <span className={data.ready ? "good" : "danger"}>{t(data.ready ? "Ready" : "Unavailable")}</span>
        <ArrowUpRight size={16} />
      </Link>
      {(data.partial || data.cursor) && <Form method="post" className="admin-actions">
        <p role="status">{t("Partial results. Continue loading to include more records.")}</p>
        {data.cursor && <Submit name="cursor" value={data.cursor} pending="Loading…">{t("Load more")}</Submit>}
      </Form>}
      <div className="admin-metrics">
        {metrics.map(([label, count, path]) =>
          <Link to={"/admin/" + path} key={label}>
            <span>{t(label)}</span><strong>{count?.toLocaleString(language) ?? "—"}</strong>
          </Link>)}
      </div>
      <section>
        <h2>{t("Recent activity on this server")}</h2>
        <p>{t("These counters reset on restart.")}</p>
        <dl className="admin-facts">{counters.map(([label, count]) =>
          <div key={label}><dt>{t(label)}</dt><dd>{count?.toLocaleString(language) ?? "—"}</dd></div>)}</dl>
      </section>
    </>
  );
}
