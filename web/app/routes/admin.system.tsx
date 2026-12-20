import { Time } from "~/components/shared/Time";
import { system } from "~/lib/client/infrastructure/api/administration";
import { readAdmin } from "~/lib/client/usecase/administration";
import { useLanguage } from "~/lib/client/usecase/localization";
import type { Route } from "./+types/admin.system";

export function clientLoader({ request }: Route.ClientLoaderArgs) {
  return readAdmin(system(request.signal));
}

export default function System({ loaderData }: Route.ComponentProps) {
  const { t, pageTitle } = useLanguage();
  const { settings, ready, smtp, smtpObservedAt } = loaderData;
  return (
    <>
      <title>{pageTitle(t("System"))}</title>
      <h1>{t("System")}</h1>
      <dl className="admin-facts">
        <div><dt>Flashlight</dt><dd className={ready ? "good" : "danger"}>{t(ready ? "Ready" : "Unavailable")}</dd></div>
        <div><dt>{t("SMTP delivery")}</dt><dd>{t(smtp === "ok" ? "Last attempt succeeded"
          : smtp === "failed" ? "Last attempt failed" : "Unknown")}
          {smtpObservedAt && <> · <Time value={smtpObservedAt} /></>}</dd></div>
      </dl>
      <section>
        <h2>{t("Runtime settings")}</h2>
        <dl className="admin-facts">{settings.map(([name, value]) =>
          <div key={name}><dt><code>{name}</code></dt><dd>{value}</dd></div>)}</dl>
      </section>
    </>
  );
}
