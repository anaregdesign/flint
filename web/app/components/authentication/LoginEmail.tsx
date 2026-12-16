import { useState } from "react";
import { useNavigation } from "react-router";
import { ChevronDown, Mail, X } from "lucide-react";
import { useLanguage } from "~/lib/client/usecase/localization";
import { forgetLoginEmail, loginEmails } from "~/lib/client/usecase/authentication";
import styles from "./LoginEmail.module.css";

export function LoginEmail() {
  const { t } = useLanguage();
  const [saved, setSaved] = useState(loginEmails);
  const [manual, setManual] = useState(false);
  const [selected, setSelected] = useState("");
  const [failed, setFailed] = useState(false);
  const choosing = saved.length > 0 && !manual;
  const busy = useNavigation().state !== "idle";

  function forget() {
    const remaining = forgetLoginEmail(selected);
    if (!remaining) {
      setFailed(true);
      return;
    }
    setSaved(remaining);
    setSelected("");
    setFailed(false);
  }

  return (
    <fieldset className={styles.field} disabled={busy}>
      <label htmlFor="login-email">{t("Email address (optional)")}</label>
      <div className={styles.control}>
        <Mail size={19} aria-hidden />
        {choosing ? (
          <>
            <select id="login-email" name="email" value={selected} onChange={event => {
              setSelected(event.currentTarget.value);
              setFailed(false);
            }}>
              <option value="">{t("Choose a passkey without an email")}</option>
              {saved.map(email => <option key={email} value={email}>{email}</option>)}
            </select>
            <ChevronDown size={19} aria-hidden />
          </>
        ) : (
          <input id="login-email" type="email" name="email" autoComplete="username"
            autoCapitalize="none" spellCheck={false} placeholder="you@example.com" />
        )}
      </div>
      {saved.length > 0 && (
        <div className={styles.links}>
          <button type="button" className="plain" onClick={() => {
            setManual(!manual);
            setSelected("");
            setFailed(false);
          }}>{t(choosing ? "Enter another email" : "Choose a saved email")}</button>
          {choosing && selected && (
            <button type="button" className="plain" onClick={forget}>
              <X size={16} aria-hidden />{t("Forget this email")}
            </button>
          )}
        </div>
      )}
      {failed && <small role="alert">{t("Couldn’t remove this email. Check your browser’s site data settings.")}</small>}
      {!selected && (
        <label className={styles.remember}>
          <input type="checkbox" name="remember" />
          {t("Save my email in this browser")}
        </label>
      )}
    </fieldset>
  );
}
