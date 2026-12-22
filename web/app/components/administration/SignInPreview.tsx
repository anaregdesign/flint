import { ArrowUpRight, Fingerprint } from "lucide-react";
import type { Theme } from "~/lib/client/infrastructure/api/appearance";
import { useLanguage } from "~/lib/client/usecase/localization";
import { SignInInstructions } from "../authentication/SignInInstructions";
import { ThemePattern } from "../authentication/ThemePattern";
import { BrandMark } from "../shared/BrandMark";
import styles from "./SignInPreview.module.css";

export function SignInPreview({ name, theme }: { name: string; theme: Theme }) {
  const { t } = useLanguage();
  return (
    <figure className={styles.preview}>
      <figcaption>{t("Sign-in preview")}</figcaption>
      <div className={styles.window} data-theme={theme}>
        <ThemePattern theme={theme} />
        <div className={styles.brand}>
          <BrandMark /><bdi>{name}</bdi>
        </div>
        <div className={styles.panel}>
          <b>{t("Welcome back")}</b>
          <SignInInstructions name={name} />
          <span><Fingerprint aria-hidden size={17} />{t("Sign in with a passkey")}</span>
          <span>{t("Create an account")}<ArrowUpRight aria-hidden size={16} /></span>
        </div>
      </div>
    </figure>
  );
}
