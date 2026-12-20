import { AnnouncementEditor } from "~/components/administration/Center";
import { useCenterText } from "~/lib/client/usecase/centerText";
import type { ShouldRevalidateFunctionArgs } from "react-router";
import { TermsEditor } from "~/components/administration/TermsEditor";
import { readAdminTerms } from "~/lib/client/infrastructure/api/terms";
import { readAdmin } from "~/lib/client/usecase/administration";
import { useLanguage } from "~/lib/client/usecase/localization";
import { saveTerms } from "~/lib/client/usecase/terms";
import { termsText } from "~/lib/client/usecase/termsText";
import type { Route } from "./+types/admin.terms";

export function clientLoader({ request }: Route.ClientLoaderArgs) {
  return readAdmin(readAdminTerms(request.signal));
}

export function clientAction({ request }: Route.ClientActionArgs) {
  return saveTerms(request);
}

// Preserve the draft and the original version on conflict or a failed proof.
export function shouldRevalidate({ actionResult, defaultShouldRevalidate }: ShouldRevalidateFunctionArgs) {
  return actionResult?.error ? false : defaultShouldRevalidate;
}

export default function TermsSettings({ loaderData, actionData }: Route.ComponentProps) {
  const { language, pageTitle } = useLanguage();
  const labels = termsText(language);
  const label = useCenterText();
  return (
    <>
      <title>{pageTitle(labels.title)}</title>
      <h1>{labels.title}</h1>
      <p>{loaderData.default_language ? labels.published : labels.introduction}</p>
      <p>{label("publishTerms")}</p>
      <TermsEditor key={loaderData.version} saved={loaderData} feedback={actionData} />
      <AnnouncementEditor />
    </>
  );
}
