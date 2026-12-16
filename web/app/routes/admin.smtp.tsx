import { SMTPForm } from "~/components/administration/SMTPForm";
import { Notice } from "~/components/shared/Notice";
import { readSMTP } from "~/lib/client/infrastructure/api/smtp";
import { readAdmin } from "~/lib/client/usecase/administration";
import { useLanguage } from "~/lib/client/usecase/localization";
import { mailText } from "~/lib/client/usecase/mailText";
import { saveSMTP } from "~/lib/client/usecase/smtp";
import type { Route } from "./+types/admin.smtp";

export function clientLoader({ request }: Route.ClientLoaderArgs) {
  return readAdmin(readSMTP(request.signal));
}

export function clientAction({ request }: Route.ClientActionArgs) {
  return saveSMTP(request);
}

export default function SMTP({ loaderData, actionData }: Route.ComponentProps) {
  const { language, pageTitle } = useLanguage();
  const labels = mailText(language);
  return (
    <>
      <title>{pageTitle(labels.title)}</title>
      <h1>{labels.title}</h1>
      <p>{loaderData.overridden ? labels.override : labels.source}</p>
      <Notice feedback={actionData} />
      <SMTPForm key={loaderData.version} saved={loaderData} />
    </>
  );
}
