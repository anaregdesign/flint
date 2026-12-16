import type { ShouldRevalidateFunctionArgs } from "react-router";
import { ConfirmAction } from "~/components/administration/ConfirmAction";
import { Pager } from "~/components/administration/Pager";
import { Time } from "~/components/administration/Time";
import { Notice } from "~/components/shared/Notice";
import { mail } from "~/lib/client/infrastructure/api/administration";
import { field, readAdmin, change } from "~/lib/client/usecase/administration";
import { useLanguage } from "~/lib/client/usecase/localization";
import type { Route } from "./+types/admin.mail";

export function clientLoader({ request }: Route.ClientLoaderArgs) {
  return readAdmin(mail(request.signal));
}

export async function clientAction({ request }: Route.ClientActionArgs) {
  const form = await request.formData();
  return form.has("cursor")
    ? { page: await readAdmin(mail(request.signal, field(form, "cursor"))) }
    : { feedback: await change(request.signal, form) };
}

export function shouldRevalidate({ formData, defaultShouldRevalidate }: ShouldRevalidateFunctionArgs) {
  return formData?.has("cursor") ? false : defaultShouldRevalidate;
}

export default function Mail({ loaderData, actionData }: Route.ComponentProps) {
  const { t, pageTitle } = useLanguage();
  const data = actionData?.page ?? loaderData;
  return (
    <>
      <title>{pageTitle(t("Mail queue"))}</title>
      <h1>{t("Mail queue")}</h1>
      <Notice feedback={actionData?.feedback} />
      {!data.items.length && <p>{t("No matching records on this page.")}</p>}
      <div>{data.items.map(item =>
        <article key={item.id} className="admin-record">
          <div className="admin-heading">
            <strong>{item.purpose}</strong>
            {item.failed && <span className="danger">{t("Last attempt failed")}</span>}
          </div>
          <code>{item.id}</code>
          <dl className="admin-details">
            <div><dt>{t("Attempts")}</dt><dd>{item.attempts ?? "—"}</dd></div>
            <div><dt>{t("Next attempt")}</dt><dd><Time value={item.next} /></dd></div>
            <div><dt>{t("Deadline")}</dt><dd><Time value={item.deadline} /></dd></div>
          </dl>
          {item.failed && <ConfirmAction action="retry-mail" label="Retry delivery" fields={{ id: item.id }}
            target={item.id} explanation="The worker will recheck eligibility. The original deadline stays in effect." />}
        </article>)}</div>
      <Pager first={!actionData?.page} cursor={data.cursor} />
    </>
  );
}
