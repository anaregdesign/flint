import type { ReactNode } from "react";
import { Link, useRevalidator } from "react-router";
import { ArrowUpRight } from "lucide-react";
import { useLanguage } from "~/lib/client/usecase/localization";
import { restart, type appContext } from "~/lib/client/usecase/authentication";
import { Notice } from "../shared/Notice";
import styles from "./AuthLayout.module.css";

type Props = { app: Awaited<ReturnType<typeof appContext>>; children: ReactNode };

export function Destination({ app }: { app: { origin: string; selfService: boolean } }) {
  const { t } = useLanguage();
  return (
    <div>
      <small>{t("Return to")} <code dir="ltr">{app.origin}</code></small>
      {app.selfService && <div className="warning">{t("Unverified app. Check the destination before continuing.")}</div>}
    </div>
  );
}

export function AppContext({ app, children }: Props) {
  const { t, pageTitle } = useLanguage();
  const retry = useRevalidator();
  if (!app) return children;
  if ("error" in app) return (
    <>
      <title>{pageTitle(t("Request unavailable"))}</title>
      <h1>{t("Request unavailable")}</h1>
      <Notice feedback={app} />
      {app.error !== restart && <button type="button" disabled={retry.state !== "idle"}
        onClick={() => void retry.revalidate()}>{t("Try again")}</button>}
      <Link to="/login">{t("Return to sign in")}</Link>
    </>
  );
  return (
    <>
      <div className={styles.caller}>
        <ArrowUpRight size={20} aria-hidden />
        <div>
          <small>{t("Requesting app")}</small>
          <strong><bdi>{app.name}</bdi></strong>
          <small>{t("Client ID")} <bdi>{app.id}</bdi></small>
          <Destination app={app} />
        </div>
      </div>
      {children}
    </>
  );
}
