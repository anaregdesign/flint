import { Form, Link, useNavigation, useSearchParams } from "react-router";
import { ArrowLeft, ArrowRight, MailCheck } from "lucide-react";
import { Notice } from "../shared/Notice";
import { Submit } from "../shared/Submit";
import { pathWithFlow } from "~/lib/client/usecase/authentication";

type Props = {
  purpose: "signup" | "recovery";
  result?: { email: string; sent?: boolean; error?: string };
};

export function RequestLink({ purpose, result }: Props) {
  const [query] = useSearchParams();
  const flow = query.get("flow");
  const signingUp = purpose === "signup";
  const busy = useNavigation().state !== "idle";
  const title = signingUp ? "Create an account" : "Recover access";
  const back = pathWithFlow("/login", flow);
  return (
    <>
      <title>{title} · Flint</title>
      <Link className="back" to={back}><ArrowLeft size={17} />Back to sign in</Link>
      {result?.sent ? <>
        <MailCheck className="symbol" size={35} />
        <h1>Check your inbox</h1>
        <p role="status">If <strong>{result.email}</strong> is eligible, you’ll receive a link to {signingUp ? "set up your first passkey" : "replace your passkeys"}.</p>
        {flow && <p>After setting up your passkey, come back to this tab to continue to your app.</p>}
        <Link className="button" to={back}>Continue to sign in <ArrowRight size={18} /></Link>
        <Form method="post">
          <input type="hidden" name="email" value={result.email} />
          <Submit className="plain" pending="Sending…">Send another link</Submit>
        </Form>
      </> : <>
        <h1>{title}</h1>
        <p>{signingUp
          ? "Confirm your email, then create a passkey to sign in without a password."
          : "We’ll email you a link to replace all your passkeys. You’ll keep the same account."}</p>
        <Form method="post" className="stack">
          <label>Email address
            <input type="email" autoComplete="email" name="email" placeholder="you@example.com"
              required readOnly={busy} defaultValue={result?.email} />
          </label>
          <Notice feedback={result} />
          <Submit pending="Sending…">{signingUp ? "Send confirmation link" : "Send recovery link"} <ArrowRight size={19} /></Submit>
        </Form>
      </>}
    </>
  );
}
