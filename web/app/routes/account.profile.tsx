import { useLanguage } from "~/lib/client/usecase/localization";
import { Form, useOutletContext } from "react-router";
import { Submit } from "~/components/shared/Submit";
import { Notice } from "~/components/shared/Notice";
import { ProfileChoice } from "~/components/account/ProfileChoice";
import { UploadIcon } from "~/components/account/UploadIcon";
import { ProfilePicture } from "~/components/account/ProfilePicture";
import { saveProfile } from "~/lib/client/usecase/settings";
import type { Account } from "~/lib/client/infrastructure/api/account";
import type { Route } from "./+types/account.profile";

export function clientAction({ request }: Route.ClientActionArgs) {
  return saveProfile(request);
}

export default function Profile({ actionData }: Route.ComponentProps) {
  const { t, pageTitle } = useLanguage();
  const { profile, avatarSeed, hasAvatar } = useOutletContext<Account>();
  return (
    <>
      <title>{pageTitle(t("Profile"))}</title>
      <h1>{t("Profile")}</h1>
      <p>{t("All fields are optional. Clear a field and save to remove it. Approved apps may use these details as suggestions.")}</p>
      <Form method="post" className="stack" autoComplete="off">
        <ProfilePicture seed={avatarSeed} initial={profile.picture} />
        <label>{t("Nickname")}
          <input name="nickname" defaultValue={profile.nickname} />
        </label>
        <div className="two">
          <ProfileChoice name="locale" label={t("Language tag")} initial={profile.locale} />
          <ProfileChoice name="zoneinfo" label={t("Time zone")} initial={profile.zoneinfo} />
        </div>
        <Notice feedback={actionData} />
        <Submit pending="Saving…">{t("Save profile")}</Submit>
      </Form>
      <UploadIcon present={hasAvatar} />
    </>
  );
}
