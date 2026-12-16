import { useLanguage } from "~/lib/client/usecase/localization";
import { Form, useOutletContext } from "react-router";
import { Submit } from "~/components/shared/Submit";
import { Notice } from "~/components/shared/Notice";
import { ProfileChoice } from "~/components/account/ProfileChoice";
import { saveProfile } from "~/lib/client/usecase/settings";
import type { Account } from "~/lib/client/infrastructure/api/account";
import type { Route } from "./+types/account.profile";

export function clientAction({ request }: Route.ClientActionArgs) {
  return saveProfile(request);
}

export default function Profile({ actionData }: Route.ComponentProps) {
  const { t, pageTitle } = useLanguage();
  const { profile } = useOutletContext<Account>();
  return (
    <>
      <title>{pageTitle(t("Profile"))}</title>
      <h1>{t("Profile")}</h1>
      <p>{t("All fields are optional. Clear a field and save to remove it. Approved apps may use these details as suggestions.")}</p>
      <Form method="post" className="stack" autoComplete="off">
        <label>{t("Nickname")}
          <input name="nickname" defaultValue={profile.nickname} />
        </label>
        <label>{t("Picture URL")}
          <input name="picture" type="url" pattern="https://.+" placeholder="https://example.com/photo.jpg" defaultValue={profile.picture} />
          <small>{t("{service} stores only the HTTPS address.")}</small>
        </label>
        <div className="two">
          <ProfileChoice name="locale" label={t("Language tag")} initial={profile.locale} />
          <ProfileChoice name="zoneinfo" label={t("Time zone")} initial={profile.zoneinfo} />
        </div>
        <Notice feedback={actionData} />
        <Submit pending="Saving…">{t("Save profile")}</Submit>
      </Form>
    </>
  );
}
