import { useRef, type ReactNode } from "react";
import { CircleHelp, LockKeyhole, X } from "lucide-react";
import { Brand } from "../shared/Brand";
import styles from "./AuthLayout.module.css";

export function AuthLayout({ children }: { children: ReactNode }) {
  const help = useRef<HTMLDialogElement>(null);
  return (
    <div className={styles.frame}>
      <header className={styles.top}>
        <Brand />
        <button type="button" className="plain" onClick={() => help.current?.showModal()}>
          <CircleHelp size={18} aria-hidden /> Help
        </button>
      </header>
      <div className={styles.landscape} aria-hidden />
      <main className={styles.body}>
        <section className={styles.panel}>{children}</section>
        <footer className={styles.foot}>
          <LockKeyhole size={15} aria-hidden />
          <span>{typeof window !== "undefined" ? window.location.host : "Flint"}</span>
        </footer>
      </main>
      <dialog ref={help} aria-labelledby="help-title">
        <form method="dialog"><button className="plain" aria-label="Close help"><X size={22} /></button></form>
        <h2 id="help-title">Sign-in help</h2>
        <h3>What is a passkey?</h3>
        <p>A passkey lets you use your fingerprint, face, device PIN or security key to sign in. Flint never receives your PIN or biometric data.</p>
        <h3>Can’t find your passkey?</h3>
        <p>Choose another device in the passkey prompt, or check your password manager. If you’ve lost all your passkeys, use the recovery link on the sign-in page.</p>
        <h3>Waiting for an email?</h3>
        <p>Check your spam folder and confirm the address you entered. If a link has expired, request a new one.</p>
      </dialog>
    </div>
  );
}
