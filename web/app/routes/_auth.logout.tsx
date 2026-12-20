import { useCenterText } from "~/lib/client/usecase/centerText";
import { useLanguage } from "~/lib/client/usecase/localization";
import { Form, Link } from "react-router";
import { LogOut } from "lucide-react";
import { Submit } from "~/components/shared/Submit";
import { Notice } from "~/components/shared/Notice";
import { signOut } from "~/lib/client/usecase/authentication";
import type { Route } from "./+types/_auth.logout";

export function clientAction({ request }: Route.ClientActionArgs) {
  return signOut(request.signal);
}

export default function Logout({ actionData }: Route.ComponentProps) {
  const label = useCenterText();
  const { t, pageTitle } = useLanguage();
  if (actionData?.message) return (
    <>
      <title>{pageTitle(t("Signed out"))}</title>
      <h1>{t("Signed out")}</h1>
      <p role="status">{t(actionData.message)} {t("If you’re on a shared device, remember to sign out of each connected app too.")}</p>
      <Link className="button" to="/login">{t("Back to sign in")}</Link>
    </>
  );
  return (
    <>
      <title>{pageTitle(t("Sign out"))}</title>
      <h1>{t("Sign out of {service}?")}</h1>
      <p>{t("This ends your {service} session in this browser. Sign out of connected apps separately.")}</p>
      <Form method="post" className="stack">
        <Notice feedback={actionData} />
        <Submit pending="Signing out…"><LogOut size={19} />{t("Sign out")}</Submit>
        <Link className="button secondary" to="/account">{t("Cancel")}</Link>
      </Form>
      <Link to="/account/sessions#all">{label("everywhere")}</Link>
    </>
  );
}
