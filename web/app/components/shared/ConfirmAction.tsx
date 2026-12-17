import { useId, useRef, type ReactNode } from "react";
import { Form, useNavigation } from "react-router";
import { Fingerprint } from "lucide-react";
import { useLanguage, type Message } from "~/lib/client/usecase/localization";

type Props = {
  action: string; label: Message; explanation: Message; target: string;
  fields?: Record<string, string>; danger?: boolean; children?: ReactNode;
};

export function ConfirmAction({ action, label, explanation, target, fields, danger, children }: Props) {
  const { t } = useLanguage();
  const modal = useRef<HTMLDialogElement>(null);
  const title = useId();
  const navigation = useNavigation();
  const pending = navigation.formData?.get("action") === action &&
    Object.entries(fields ?? {}).every(([key, value]) => navigation.formData?.get(key) === value);
  return (
    <>
      <button type="button" className={danger ? "secondary danger" : "secondary"}
        disabled={navigation.state !== "idle"} aria-busy={pending} onClick={() => modal.current?.showModal()}>
        {t(pending ? "Verifying…" : label)}
      </button>
      <dialog ref={modal} aria-labelledby={title}>
        <Form method="post" className="stack" autoComplete="off" onSubmit={() => modal.current?.close()}>
          <h2 id={title}>{t(label)}</h2>
          <strong><bdi>{target}</bdi></strong>
          <p>{t(explanation)}</p>
          {children}
          <p>{t("Verify with your own passkey to confirm this change.")}</p>
          <input type="hidden" name="action" value={action} />
          {Object.entries(fields ?? {}).map(([key, value]) =>
            <input key={key} type="hidden" name={key} value={value} />)}
          {action === "delete" && <label>{t("Enter the account ID to confirm deletion.")}
            <input name="confirm" autoComplete="off" required pattern={target} />
          </label>}
          <button type="button" className="secondary" onClick={() => modal.current?.close()}>{t("Cancel")}</button>
          <button type="submit"><Fingerprint size={17} />{t("Verify and continue")}</button>
        </Form>
      </dialog>
    </>
  );
}
