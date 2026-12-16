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
          ? "If {value} is eligible, you’ll receive a link to set up your first passkey."
          : "If {value} is eligible, you’ll receive a link to replace your passkeys."}>
          <strong>{result.email}</strong>
        </LocalizedDetail></p>
        {flow && <p>{t("After setting up your passkey, come back to this tab to continue to your app.")}</p>}
        <Link className="button" to={back}>{t("Continue to sign in")} <ArrowRight size={18} /></Link>
        <Form method="post">
          <input type="hidden" name="email" value={result.email} />
          <Submit className="plain" pending="Sending…">{t("Send another link")}</Submit>
        </Form>
      </> : <>
        <h1>{title}</h1>
        <p>{t(signingUp
          ? "Confirm your email, then create a passkey to sign in without a password."
          : "We’ll email you a link to replace all your passkeys. You’ll keep the same account.")}</p>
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
    </>
  );
}
