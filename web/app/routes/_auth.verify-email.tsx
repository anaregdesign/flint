import { Link, useFetcher } from "react-router";
import { ArrowRight, CircleCheck, Fingerprint, MailCheck } from "lucide-react";
import { Notice } from "~/components/shared/Notice";
import { readLink } from "~/lib/client/infrastructure/browser/links";
import { pathWithFlow, verify } from "~/lib/client/usecase/authentication";
import type { Route } from "./+types/_auth.verify-email";

export function clientLoader({ url }: Route.ClientLoaderArgs) {
  return readLink(url.searchParams.get("purpose"));
}

// The fragment is consumed from the address bar exactly once, on entry.
export const shouldRevalidate = () => false;

export function clientAction({ request }: Route.ClientActionArgs) {
  return verify(request);
}

export default function VerifyEmail({ loaderData: link }: Route.ComponentProps) {
  const confirm = useFetcher<typeof clientAction>();
  const enroll = useFetcher<typeof clientAction>();
  if (!link) return (
    <>
      <title>Link unavailable · Flint</title>
      <h1>Open your link again</h1>
      <p>This page is missing the full link. Open the original message or request another link.</p>
      <Link className="button" to="/login">Back to sign in</Link>
    </>
  );
  const { purpose, secret } = link;
  const trusted = purpose === "admin" || purpose === "bootstrap";
  const recovery = purpose === "recovery" || purpose === "admin";
  const email = purpose === "email";
  const retry = email ? "/account" : recovery ? "/recovery" : "/signup";
  const grant = trusted ? secret : confirm.data?.grant;
  if (confirm.data?.complete || enroll.data?.complete) return (
    <>
      <title>Confirmation complete · Flint</title>
      <CircleCheck className="symbol" size={36} />
      <h1>{email ? "Email updated" : recovery ? "Passkey replaced" : "Account ready"}</h1>
      <p role="status">{email ? "Your new email address is verified." :
        "Sign in with your new passkey. If you started in another tab, return there to continue."}</p>
      <Link className="button" to={email ? "/account" : pathWithFlow("/login", enroll.data?.flow ?? null)}>
        {email ? "View account" : "Continue to sign in"} <ArrowRight size={19} />
      </Link>
    </>
  );
  const busy = confirm.state !== "idle" || enroll.state !== "idle";
  const feedback = grant ? enroll.data : confirm.data;
  return (
    <>
      <title>{email ? "Change email" : recovery ? "Recover access" : "Set up your account"} · Flint</title>
      {grant ? <Fingerprint className="symbol" size={36} /> : <MailCheck className="symbol" size={36} />}
      <h1>{grant ? "Create a passkey" : email ? "Change your email" : recovery ? "Recover your account" : "Confirm your email"}</h1>
      <p>{grant ? (recovery
        ? "Saving a new passkey removes your old passkeys and signs you out of all Flint sessions."
        : "Follow the prompt on your device to save a passkey. You’ll use it each time you sign in.") :
        email ? "Confirm this address to replace your current email. We’ll notify your old address." :
        recovery ? "Only continue if you requested recovery. You’ll create a replacement passkey next." :
        "Confirm that you requested this account. You’ll create your first passkey next."}</p>
      <Notice feedback={feedback} />
      <button type="button" disabled={busy} aria-busy={busy} onClick={() => {
        if (grant) void enroll.submit({ purpose, grant }, { method: "post" });
        else void confirm.submit({ purpose, token: secret }, { method: "post" });
      }}>
        {busy ? "Please wait…" : grant ? "Create passkey" : email ? "Confirm new email" : recovery ? "Continue recovery" : "Confirm email"}
        <ArrowRight size={19} />
      </button>
      {feedback?.error && !trusted && <Link to={retry}>Request a new link</Link>}
    </>
  );
}
