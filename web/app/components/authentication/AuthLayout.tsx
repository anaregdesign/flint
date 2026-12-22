import { LanguageSwitch } from "../shared/LanguageSwitch";
import { useLanguage } from "~/lib/client/usecase/localization";
import { useRef, type ReactNode } from "react";
import { CircleHelp, LockKeyhole, X } from "lucide-react";
import { defaultTheme } from "~/lib/client/infrastructure/api/appearance";
import { ThemePattern } from "./ThemePattern";
import { Brand } from "../shared/Brand";
import styles from "./AuthLayout.module.css";

export function AuthLayout({ children }: { children: ReactNode }) {
  const { t, appearance } = useLanguage();
  const help = useRef<HTMLDialogElement>(null);
  return (
    <div className={styles.frame}>
      <header className={styles.top}>
        <Brand />
        <div className="tools">
          <LanguageSwitch />
          <button type="button" className="plain" onClick={() => help.current?.showModal()}>
            <CircleHelp size={18} aria-hidden /> {t("Help")}
          </button>
        </div>
      </header>
      <ThemePattern theme={appearance?.theme ?? defaultTheme} />
      <main className={styles.body}>
        <section className={styles.panel}>{children}</section>
      </main>
      <footer className={styles.foot}>
        <LockKeyhole size={14} aria-hidden />
        <span>{typeof window !== "undefined" ? window.location.host : ""}</span>
      </footer>
      <dialog ref={help} aria-labelledby="help-title">
        <form method="dialog"><button className="plain" aria-label={t("Close help")}><X size={22} /></button></form>
        <h2 id="help-title">{t("Sign-in help")}</h2>
        <h3>{t("What is a passkey?")}</h3>
        <p>{t("A passkey lets you use your fingerprint, face, device PIN or security key to sign in. {service} never receives your PIN or biometric data.")}</p>
        <h3>{t("Can’t find your passkey?")}</h3>
        <p>{t("Choose another device in the passkey prompt, or check your password manager. If you’ve lost all your passkeys, use the recovery link on the sign-in page.")}</p>
        <h3>{t("Waiting for an email?")}</h3>
        <p>{t("Check your spam folder and confirm the address you entered. If a link has expired, request a new one.")}</p>
      </dialog>
    </div>
  );
}
