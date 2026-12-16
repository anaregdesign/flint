import { useRef } from "react";
import { Form, useNavigation } from "react-router";
import { Fingerprint } from "lucide-react";

type Props = { id: string; number: number; removable: boolean };

export function PasskeyRow({ id, number, removable }: Props) {
  const confirmation = useRef<HTMLDialogElement>(null);
  const navigation = useNavigation();
  const label = `Passkey ${number}`;
  const shortID = id.length > 12 ? id.slice(0, 12) + "…" : id;
  return (
    <div className="row">
      <Fingerprint size={23} />
      <div>{label}<br /><code>{shortID}</code></div>
      {removable ? <>
        <dialog ref={confirmation} aria-label={`Remove ${label}`}>
          <Form method="post" className="stack" onSubmit={() => confirmation.current?.close()}>
            <h2>Remove {label}?</h2>
            <p>You’ll no longer be able to sign in with <code>{shortID}</code>. Make sure you can use another passkey.</p>
            <input type="hidden" name="id" value={id} />
            <button type="button" className="secondary" onClick={() => confirmation.current?.close()}>Cancel</button>
            <button type="submit">Verify and remove</button>
          </Form>
        </dialog>
        <button type="button" className="secondary danger" aria-label={`Remove passkey ${number}`}
          disabled={navigation.state !== "idle"} onClick={() => confirmation.current?.showModal()}>
          {navigation.formData?.get("id") === id ? "Verifying…" : "Remove"}
        </button>
      </> : <small>Required</small>}
    </div>
  );
}
