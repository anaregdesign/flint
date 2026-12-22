import { useState } from "react";
import { Link, useSearchParams } from "react-router";
import { exchangeCode, external, recover, useAccessOptions, useAccessTask } from "~/lib/client/usecase/access";
import { accessText } from "~/lib/client/usecase/accessText";
import { pathWithFlow } from "~/lib/client/usecase/authentication";
import { Notice } from "../shared/Notice";
import { useLanguage } from "~/lib/client/usecase/localization";

export function LoginOptions() {
  const [query] = useSearchParams();
  const flow = query.get("flow");
  const options = useAccessOptions();
  const { language } = useLanguage();
  const labels = accessText[language];
  const { busy, failed, pending, run } = useAccessTask();
  const result = query.get("external");
  const resume = result === "done" && !!flow;
  return <>
    {pending || (!failed && result === "pending")
      ? <Notice feedback={{ pending: true }} />
      : (failed || result === "failed") && <p role="alert">{labels.failed}</p>}
    {(resume || options.issuer) && <button type="button" className="secondary" disabled={busy}
      onClick={() => void run(signal => external(signal, resume ? "resume" : "login", flow ?? undefined))}>
      {resume ? labels.next : <>{labels.using} <bdi>{options.issuer}</bdi></>}
    </button>}
  </>;
}

export function InvitationGate({ children }: { children: React.ReactNode }) {
  const [query] = useSearchParams();
  const options = useAccessOptions();
  const { language, t, pageTitle } = useLanguage();
  if (options.invitation === undefined) return <p role="status">{t("Loading…")}</p>;
  if (!options.invitation) return children;
  return <>
    <title>{pageTitle(t("Create an account"))}</title>
    <h1>{t("Create an account")}</h1>
    <p>{accessText[language].invitation}</p>
    <Link to={pathWithFlow("/login", query.get("flow"))}>{t("Back to sign in")}</Link>
    <Link to={pathWithFlow("/recovery", query.get("flow"))}>{t("Recover access")}</Link>
  </>;
}

export function RecoverByCode() {
  const [query] = useSearchParams();
  const { language, t } = useLanguage();
  const labels = accessText[language];
  const [grant, setGrant] = useState("");
  const [restart, setRestart] = useState(false);
  const [open, setOpen] = useState(false);
  const { busy, failed, pending, run } = useAccessTask();
  if (restart) return <>
    <p role="status">{t("Your passkey is ready. Return to the app to start a new sign-in request.")}</p>
    <Link to="/login">{t("Continue to sign in")}</Link>
  </>;
  return <details onToggle={event => setOpen(event.currentTarget.open)}>
    <summary>{labels.use}</summary>
    {open && <form className="stack" method="post" onSubmit={event => {
      event.preventDefault();
      const form = new FormData(event.currentTarget);
      void run(async signal => {
        if (grant) {
          if (await recover(signal, grant, query.get("flow")) === "restart") setRestart(true);
        } else setGrant(await exchangeCode(signal, String(form.get("address")).trim(), String(form.get("code"))));
      });
    }}>
      <p>{labels.reset}</p>
      {!grant && <>
        <label>{t("Email address")}<input required type="email" autoComplete="email" name="address" /></label>
        <label>{labels.code}<input required name="code" type="password" maxLength={26} autoComplete="off" /></label>
      </>}
      <Notice feedback={{ pending }} />
      {failed && <p role="alert">{grant ? labels.error : labels.invalid}</p>}
      <button disabled={busy}>{grant ? t("Create passkey") : labels.use}</button>
    </form>}
  </details>;
}
