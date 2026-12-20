import { SupportLink } from "~/components/account/AccountCenter";
import { LocalizedDetail } from "~/components/shared/LocalizedDetail";
import { useLanguage } from "~/lib/client/usecase/localization";
import { Form, Link, useNavigation, useSearchParams } from "react-router";
import { ArrowLeft, ArrowRight, MailCheck } from "lucide-react";
import type { Feedback } from "~/lib/client/usecase/feedback";
import { Notice } from "../shared/Notice";
import { Submit } from "../shared/Submit";
import { pathWithFlow } from "~/lib/client/usecase/authentication";
import { useRegistrationTerms } from "~/lib/client/usecase/terms";
import { RegistrationTerms } from "../shared/Terms";

type Props = {
  purpose: "signup" | "recovery";
  result?: Feedback & { email: string; sent?: boolean };
};

export function RequestLink({ purpose, result }: Props) {
  const { t, pageTitle } = useLanguage();
  const [query] = useSearchParams();
  const flow = query.get("flow");
  const signingUp = purpose === "signup";
  const policy = useRegistrationTerms(signingUp && !result?.sent);
  const busy = useNavigation().state !== "idle";
  const title = t(signingUp ? "Create an account" : "Recover access");
  const back = pathWithFlow("/login", flow);
  return (
    <>
      <title>{pageTitle(title)}</title>
      <Link className="back" to={back}><ArrowLeft size={17} />{t("Back to sign in")}</Link>
      {result?.sent ? <>
        <MailCheck className="symbol" size={35} />
        <h1>{t("Check your inbox")}</h1>
        <p role="status"><LocalizedDetail message={signingUp
          ? "Check {value} for a link to set up your first passkey. Only new accounts receive a signup link."
          : "If email recovery is enabled, check {value} for a link to replace your passkeys."}>
          <strong>{result.email}</strong>
        </LocalizedDetail></p>
        {flow && <p>{t("After setting up your passkey, come back to this tab to continue to your app.")}</p>}
        <small>{t("Check your spam folder and confirm the address you entered. If a link has expired, request a new one.")}</small>
        <Link className="button" to={back}>{t("Continue to sign in")} <ArrowRight size={18} /></Link>
        <Form method="post">
          <input type="hidden" name="email" value={result.email} />
          <Submit className="plain" pending="Sending…">{t("Send another link")}</Submit>
        </Form>
      </> : <>
        <h1>{title}</h1>
        <p>{t(signingUp
          ? "Confirm your email, then create a passkey to sign in without a password."
          : "If email recovery is enabled, a link lets you replace all your passkeys and keep your account.")}</p>
        <Form method="post" className="stack">
          <label>{t("Email address")}
            <input type="email" autoComplete="email" name="email" placeholder="you@example.com"
              required readOnly={busy} defaultValue={result?.email} />
          </label>
          {signingUp && <RegistrationTerms {...policy} />}
          <Notice feedback={result} />
          <Submit pending="Sending…" disabled={signingUp && !policy.terms}>
            {t(signingUp ? "Send confirmation link" : "Send recovery link")} <ArrowRight size={19} />
          </Submit>
        </Form>
      </>}
      {signingUp ? <p className="after">{t("Already have an account from another app?")}{" "}
        <Link to={back}>{t("Sign in")}</Link> · <Link to={pathWithFlow("/recovery", flow)}>{t("Recover access")}</Link>
      </p> : <p className="after">{t("Administrators and people who turned off email recovery must contact the operator for independent verification.")}</p>}
      {!signingUp && <SupportLink />}
    </>
  );
}
