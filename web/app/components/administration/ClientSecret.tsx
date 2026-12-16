import { useEffect, useRef } from "react";
import { useNavigate } from "react-router";
import { useLanguage } from "~/lib/client/usecase/localization";

export function ClientSecret({ id, secret }: { id: string; secret: string }) {
  const { t } = useLanguage();
  const modal = useRef<HTMLDialogElement>(null);
  const navigate = useNavigate();
  useEffect(() => { modal.current?.showModal(); }, []);
  // A GET clears action data and removes the one-time secret from the UI.
  return (
    <dialog ref={modal} aria-labelledby="secret-title" onClose={() => void navigate("/admin/clients", { replace: true })}>
      <form className="stack" method="dialog">
        <h2 id="secret-title">{t("Client secret")}</h2>
        <strong>{id}</strong>
        <p>{t("Store this secret securely now. After closing, you must rotate it to obtain a new one.")}</p>
        <pre>{secret}</pre>
        <button type="submit">{t("I saved the secret")}</button>
      </form>
    </dialog>
  );
}
