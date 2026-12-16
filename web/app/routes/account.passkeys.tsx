import { useLanguage } from "~/lib/client/usecase/localization";
import { Form, useOutletContext } from "react-router";
import { Plus } from "lucide-react";
import { PasskeyRow } from "~/components/account/PasskeyRow";
import { Submit } from "~/components/shared/Submit";
import { Notice } from "~/components/shared/Notice";
import { changeKey } from "~/lib/client/usecase/settings";
import type { Account } from "~/lib/client/infrastructure/api/account";
import type { Route } from "./+types/account.passkeys";

export function clientAction({ request }: Route.ClientActionArgs) {
  return changeKey(request);
}

export default function Passkeys({ actionData }: Route.ComponentProps) {
  const { t, pageTitle } = useLanguage();
  const { passkeys } = useOutletContext<Account>();
  return (
    <>
      <title>{pageTitle(t("Passkeys"))}</title>
      <h1>{t("Passkeys")}</h1>
      <p>{t("Keep a second passkey on another device in case you lose access. For each change, verify with a current passkey first.")}</p>
      <div>
        {passkeys.map((id, i) => (
          <PasskeyRow key={id} id={id} number={i + 1} removable={passkeys.length > 1} />
        ))}
      </div>
      <Notice feedback={actionData} />
      <Form method="post">
        <Submit name="intent" value="add" pending="Follow the prompts…"><Plus size={19} />{t("Add passkey")}</Submit>
      </Form>
    </>
  );
}
