import { Link, useFetcher } from "react-router";
import { ArrowRight, CircleCheck, Fingerprint, MailCheck } from "lucide-react";
import { Notice } from "~/components/shared/Notice";
import type { readLink } from "~/lib/client/infrastructure/browser/links";
import { supportsPasskeys } from "~/lib/client/infrastructure/browser/passkeys";
import { pathWithFlow, type verify } from "~/lib/client/usecase/authentication";
import { useLanguage } from "~/lib/client/usecase/localization";
import { useRegistrationTerms } from "~/lib/client/usecase/terms";
import { RegistrationTerms } from "../shared/Terms";

export function Confirmation({ link, setup }: { link: ReturnType<typeof readLink>; setup?: boolean }) {
  const { t, pageTitle } = useLanguage();
  const confirm = useFetcher<typeof verify>();
  const enroll = useFetcher<typeof verify>();
  const registration = link?.purpose === "signup" || link?.purpose === "bootstrap";
  const policy = useRegistrationTerms(registration);
  if (!link) return (
    <>
      <title>{pageTitle(t("Link unavailable"))}</title>
      <h1>{t(setup ? "Set up the first administrator" : "Open your link again")}</h1>
      <p>{t(setup ? "Use the link supplied by your {service} operator. It contains a one-time setup grant."
        : "This page is missing the full link. Open the original message or request another link.")}</p>
      <Link className="button" to="/login">{t("Back to sign in")}</Link>
    </>
  );
  const { purpose, secret } = link;
  const bootstrap = purpose === "bootstrap";
  const trusted = purpose === "admin" || bootstrap;
  const recovery = purpose === "recovery" || purpose === "admin";
  const email = purpose === "email";
  const retry = email ? "/account" : recovery ? "/recovery" : "/signup";
  const grant = trusted ? secret : confirm.data?.grant;
  if (confirm.data?.complete || enroll.data?.complete) return (
    <>
      <title>{pageTitle(t("Confirmation complete"))}</title>
      <CircleCheck className="symbol" size={36} />
      <h1>{t(email ? "Email updated" : recovery ? "Passkey replaced" : "Account ready")}</h1>
      <p role="status">{t(enroll.data?.restart ? "Your passkey is ready. Return to the app to start a new sign-in request."
        : email ? "Your new email address is verified."
        : bootstrap ? "You can manage this issuer after signing in with your new passkey."
        : "Sign in with your new passkey. If you started in another tab, return there to continue.")}</p>
      <Link className="button" to={email ? "/account" : pathWithFlow("/login", enroll.data?.flow ?? null)}>
        {t(email ? "View account" : "Continue to sign in")} <ArrowRight size={19} />
      </Link>
    </>
  );
  const busy = confirm.state !== "idle" || enroll.state !== "idle";
  const unsupported = !email && !supportsPasskeys(true);
  const feedback = grant ? enroll.data : confirm.data;
  const heading = t(bootstrap ? "Set up the first administrator" : grant ? "Create a passkey"
    : email ? "Change your email" : recovery ? "Recover your account" : "Confirm your email");
  return (
    <>
      <title>{pageTitle(heading)}</title>
      {grant ? <Fingerprint className="symbol" size={36} /> : <MailCheck className="symbol" size={36} />}
      <h1>{heading}</h1>
      <p>{t(bootstrap ? "Only continue if the operator verified your identity. Saving your passkey closes initial setup."
        : grant ? (recovery
          ? "Saving a new passkey removes your old passkeys and signs you out of all {service} sessions."
          : "Follow the prompt on your device to save a passkey. You’ll use it each time you sign in.")
        : email ? "Confirm this address to replace your current email. We’ll notify your old address."
        : recovery ? "Only continue if you requested recovery. You’ll create a replacement passkey next."
        : "Confirm that you requested this account. You’ll create your first passkey next.")}</p>
      {registration && <RegistrationTerms {...policy} />}
      {unsupported && <p role="alert" className="notice warning">
        {t("This browser can’t create passkeys. Reopen the original link in an up-to-date browser outside your mail app.")}
      </p>}
      <Notice feedback={feedback} />
      <button type="button" disabled={unsupported || busy || feedback?.pending || (purpose === "signup" && !policy.terms)} aria-busy={busy} onClick={() => {
        if (grant) void enroll.submit({ purpose, grant }, { method: "post" });
        else void confirm.submit({ purpose, token: secret }, { method: "post" });
      }}>
        {t(busy ? "Please wait…" : grant ? "Create passkey" : email ? "Confirm new email"
          : recovery ? "Continue recovery" : "Confirm email")}
        <ArrowRight size={19} />
      </button>
      {feedback?.error && (trusted
        ? <p>{t("Ask your operator for a new link if this one has expired.")}</p>
        : <Link to={retry}>{t("Request a new link")}</Link>)}
    </>
  );
}
