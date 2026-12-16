import { LocalizedDetail } from "~/components/shared/LocalizedDetail";
import { useLanguage } from "~/lib/client/usecase/localization";
import { useRef } from "react";
import { Form, useNavigation } from "react-router";
import { Fingerprint } from "lucide-react";

type Props = { id: string; number: number; removable: boolean };

export function PasskeyRow({ id, number, removable }: Props) {
  const { t } = useLanguage();
  const confirmation = useRef<HTMLDialogElement>(null);
  const navigation = useNavigation();
  const label = `${t("Passkey")} ${number}`;
  const shortID = id.length > 12 ? id.slice(0, 12) + "…" : id;
  return (
    <div className="row">
      <Fingerprint size={23} />
      <div>{label}<br /><code>{shortID}</code></div>
      {removable ? <>
        <dialog ref={confirmation} aria-labelledby={`remove-${number}`}>
          <Form method="post" className="stack" onSubmit={() => confirmation.current?.close()}>
            <h2 id={`remove-${number}`}>{t("Remove Passkey {number}?").replace("{number}", String(number))}</h2>
            <p><LocalizedDetail message="You’ll no longer be able to sign in with {value}. Make sure you can use another passkey.">
              <code>{shortID}</code>
            </LocalizedDetail></p>
            <input type="hidden" name="id" value={id} />
            <button type="button" className="secondary" onClick={() => confirmation.current?.close()}>{t("Cancel")}</button>
            <button type="submit">{t("Verify and remove")}</button>
          </Form>
        </dialog>
        <button type="button" className="secondary danger" aria-label={t("Remove passkey {number}").replace("{number}", String(number))}
          disabled={navigation.state !== "idle"} onClick={() => confirmation.current?.showModal()}>
          {t(navigation.formData?.get("id") === id ? "Verifying…" : "Remove")}
        </button>
      </> : <small>{t("Required")}</small>}
    </div>
  );
}
