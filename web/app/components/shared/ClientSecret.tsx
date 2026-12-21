import { useEffect, useRef, useState } from "react";
import { useLocation, useNavigate } from "react-router";
import { useLanguage } from "~/lib/client/usecase/localization";

export function ClientSecret({ id, secret }: { id: string; secret: string }) {
  const { t } = useLanguage();
  const modal = useRef<HTMLDialogElement>(null);
  const navigate = useNavigate();
  const [dismissed, setDismissed] = useState(false);
  const { pathname } = useLocation();
  useEffect(() => {
    const dialog = modal.current!;
    dialog.showModal();
    // Never redisplay a credential after restoring the page from browser history.
    const hide = () => dialog.close();
    window.addEventListener("pagehide", hide);
    return () => window.removeEventListener("pagehide", hide);
  }, []);
  // Remove the credential immediately, even if reloading the list stalls.
  if (dismissed) return null;
  return (
    <dialog ref={modal} aria-labelledby="secret-title" onClose={() => {
      setDismissed(true);
      void navigate(pathname, { replace: true });
    }}>
      <form className="stack" method="dialog">
        <h2 id="secret-title">{t("Client secret")}</h2>
        <div>{t("Client ID")} <code>{id}</code></div>
        <p>{t("Store this secret securely now. After closing, you must rotate it to obtain a new one.")}</p>
        <pre dir="ltr">{secret}</pre>
        <button type="submit">{t("I saved the secret")}</button>
      </form>
    </dialog>
  );
}
