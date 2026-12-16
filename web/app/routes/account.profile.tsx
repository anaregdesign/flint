import { useLanguage } from "~/lib/client/usecase/localization";
import { Form, useOutletContext } from "react-router";
import { Submit } from "~/components/shared/Submit";
import { Notice } from "~/components/shared/Notice";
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
        <div className="two">
          <label>{t("Nickname")}
            <input name="nickname" defaultValue={profile.nickname} />
          </label>
          <label>{t("Suggested username")}
            <input name="preferred_username" autoCapitalize="none" defaultValue={profile.preferred_username} />
          </label>
        </div>
        <label>{t("Picture URL")}
          <input name="picture" type="url" pattern="https://.+" placeholder="https://example.com/photo.jpg" defaultValue={profile.picture} />
          <small>{t("{service} stores only the HTTPS address.")}</small>
        </label>
        <div className="two">
          <label>{t("Language tag")}
            <input name="locale" placeholder="en-US" defaultValue={profile.locale} />
          </label>
          <label>{t("Time zone")}
            <input name="zoneinfo" placeholder="Asia/Tokyo" defaultValue={profile.zoneinfo} />
          </label>
        </div>
        <Notice feedback={actionData} />
        <Submit pending="Saving…">{t("Save profile")}</Submit>
      </Form>
    </>
  );
}
