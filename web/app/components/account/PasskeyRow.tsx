import { LocalizedDetail } from "~/components/shared/LocalizedDetail";
import { useLanguage } from "~/lib/client/usecase/localization";
import { useRef } from "react";
import { Form, useNavigation } from "react-router";
import { Fingerprint } from "lucide-react";
import type { Account } from "~/lib/client/infrastructure/api/account";
import { AccessWindow } from "./AccessWindow";
import { ConfirmAction } from "../shared/ConfirmAction";
import { Time } from "../shared/Time";
import { Submit } from "../shared/Submit";

type Props = { passkey: Account["passkeys"][number]; number: number; removable: boolean };

export function PasskeyRow({ passkey: { id, label, createdAt }, number, removable }: Props) {
  const { t } = useLanguage();
  const confirmation = useRef<HTMLDialogElement>(null);
  const navigation = useNavigation();
  const title = label || `${t("Passkey")} ${number}`;
  const shortID = id.length > 12 ? id.slice(0, 12) + "…" : id;
  return (
    <article className="security-entry" aria-labelledby={`key-${number}`}>
      <div className="security-heading">
        <Fingerprint size={23} aria-hidden />
        <strong id={`key-${number}`}><bdi>{title}</bdi></strong>
        <code>{shortID}</code>
      </div>
      {createdAt && <small>{t("Registered")} <Time value={createdAt} /></small>}
      <details>
        <summary>{t("Rename passkey")}</summary>
        <Form method="post" className="stack" autoComplete="off">
          <input type="hidden" name="action" value="label-key" />
          <label>{t("Private label")}
            <input key={label} name="label" defaultValue={label} />
            <small>{t("Up to 64 characters. Leave blank to clear.")}</small>
          </label>
          <Submit name="id" value={id} intent="label-key" pending="Verifying…" className="secondary">{t("Verify and save")}</Submit>
        </Form>
      </details>
      {removable ? <div className="security-actions">
        <dialog ref={confirmation} aria-labelledby={`remove-${number}`}>
          <Form method="post" className="stack" onSubmit={() => confirmation.current?.close()}>
            <h2 id={`remove-${number}`}>{t("Remove Passkey {number}?").replace("{number}", String(number))}</h2>
            <p><LocalizedDetail message="You’ll no longer be able to sign in with {value}. Make sure you can use another passkey.">
              <bdi>{title} · <code>{shortID}</code></bdi>
            </LocalizedDetail></p>
            <p>{t("Existing sessions stay active. For a lost passkey, cancel and use the lost passkey option.")}</p>
            <input type="hidden" name="id" value={id} />
            <input type="hidden" name="action" value="remove" />
            <button type="button" className="secondary" onClick={() => confirmation.current?.close()}>{t("Cancel")}</button>
            <button type="submit">{t("Verify and remove")}</button>
          </Form>
        </dialog>
        <button type="button" className="secondary danger" aria-label={t("Remove passkey {number}").replace("{number}", String(number))}
          disabled={navigation.state !== "idle"} onClick={() => confirmation.current?.showModal()}>
          {t(navigation.formData?.get("action") === "remove" && navigation.formData.get("id") === id ? "Verifying…" : "Remove")}
        </button>
        <ConfirmAction action="lost-key" label="Report lost passkey" target={title + " · " + shortID}
          fields={{ id }} danger
          explanation="Remove this passkey and sign out of every {service} session, including this one. Make sure you can use another passkey.">
          <AccessWindow />
        </ConfirmAction>
      </div> : <small>{t("Keep at least one passkey. If this one is lost, recover your account or contact the operator.")}</small>}
    </article>
  );
}
