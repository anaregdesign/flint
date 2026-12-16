import { ArrowUpRight, Fingerprint, Mail } from "lucide-react";
import type { Theme } from "~/lib/client/infrastructure/api/appearance";
import { useLanguage } from "~/lib/client/usecase/localization";
import { BrandMark } from "../shared/BrandMark";
import styles from "./SignInPreview.module.css";

export function SignInPreview({ name, theme }: { name: string; theme: Theme }) {
  const { t } = useLanguage();
  return (
    <figure className={styles.preview}>
      <figcaption>{t("Sign-in preview")}</figcaption>
      <div className={styles.window} data-theme={theme} aria-hidden>
        <div className={styles.photo}>
          <BrandMark /><bdi>{name}</bdi>
        </div>
        <div className={styles.panel}>
          <b>{t("Welcome back")}</b>
          <div className={styles.email}><Mail size={15} />{t("Email address (optional)")}</div>
          <span><Fingerprint size={17} />{t("Sign in with a passkey")}</span>
          <span>{t("Create an account")}<ArrowUpRight size={16} /></span>
        </div>
      </div>
    </figure>
  );
}
