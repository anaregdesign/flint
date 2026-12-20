import { AccessSettings } from "~/components/account/AccessSettings";
import { useLanguage } from "~/lib/client/usecase/localization";
import { accessText } from "~/lib/client/usecase/accessText";
import { Form, useOutletContext } from "react-router";
import { Plus } from "lucide-react";
import { PasskeyRow } from "~/components/account/PasskeyRow";
import { ConfirmAction } from "~/components/shared/ConfirmAction";
import { Submit } from "~/components/shared/Submit";
import { Notice } from "~/components/shared/Notice";
import { changeKey } from "~/lib/client/usecase/settings";
import type { Account } from "~/lib/client/infrastructure/api/account";
import type { Route } from "./+types/account.passkeys";

export function clientAction({ request }: Route.ClientActionArgs) {
  return changeKey(request);
}

export default function Passkeys({ actionData }: Route.ComponentProps) {
  const { t, pageTitle, language } = useLanguage();
  const { passkeys, email, admin, staff, recoveryLocked } = useOutletContext<Account>();
  return (
    <>
      <title>{pageTitle(t("Passkeys"))}</title>
      <h1>{t("Passkeys")}</h1>
      <p>{t("Passkeys can sync across devices. Keep a backup with a different provider. We’ll email you when a passkey is added or removed.")}</p>
      <Notice feedback={actionData} />
      {passkeys.map((key, i) => (
        <PasskeyRow key={key.id} passkey={key} number={i + 1} removable={passkeys.length > 1} />
      ))}
      <Form method="post">
        <Submit name="action" value="add" pending="Follow the prompts…"><Plus size={19} />{t("Add passkey")}</Submit>
      </Form>
      <section className="stack">
        <h2>{t("Recovery")}</h2>
        {admin ? <p>{t("Only an operator can verify administrator recovery.")}</p> :
          staff ? <p>{accessText[language].staffRecovery}</p> :
          recoveryLocked ? <>
            <p>{t("Email recovery is off. If you lose every passkey, contact the operator for independent verification.")}</p>
            <ConfirmAction action="unlock-recovery" label="Turn on email recovery" target={email}
              explanation="Anyone with access to this mailbox could replace all your passkeys. Check your app’s security requirements first." />
          </> : <>
            <p>{t("Email recovery is on. If you publish or moderate content, consider requiring independent verification instead.")}</p>
            {passkeys.length < 2 ? <small>{t("Add a second passkey before turning off email recovery.")}</small> :
              <ConfirmAction action="lock-recovery" label="Turn off email recovery" target={email}
                explanation="Arrange a support contact first. If you lose all your passkeys, only the operator can restore access after independent verification." />}
          </>}
      </section>
      {!admin && !staff && !recoveryLocked && <AccessSettings />}
    </>
  );
}
