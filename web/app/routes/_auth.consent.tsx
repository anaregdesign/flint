import { Form, Link } from "react-router";
import { ArrowRight } from "lucide-react";
import { Notice } from "~/components/shared/Notice";
import { Submit } from "~/components/shared/Submit";
import { Permissions } from "~/components/shared/Permissions";
import { requestDetails } from "~/lib/client/infrastructure/api/account";
import { consent, restart } from "~/lib/client/usecase/authentication";
import type { Route } from "./+types/_auth.consent";

export async function clientLoader({ request, url }: Route.ClientLoaderArgs) {
  const flow = url.searchParams.get("flow");
  if (!flow) return null;
  return requestDetails(flow, request.signal).catch(() => null);
}

export function clientAction({ request, url }: Route.ClientActionArgs) {
  return consent(request, url.searchParams.get("flow"));
}

export default function Consent({ loaderData: app, actionData }: Route.ComponentProps) {
  if (!app) return (
    <>
      <title>Request unavailable · Flint</title>
      <h1>Request unavailable</h1>
      <p role="alert">{restart}</p>
      <Link to="/account">Go to your account</Link>
    </>
  );
  return (
    <>
      <title>Approve access · Flint</title>
      <h1>Sign in to <bdi>{app.name}</bdi>?</h1>
      <p>Continue as <strong>{app.email}</strong>. This app will receive your account identifier{app.claims.length ? " and the following details when available" : ""}.</p>
      <Permissions claims={app.claims} />
      <small>Client ID <bdi>{app.id}</bdi><br />Scopes <bdi>{app.scopes.join(", ")}</bdi></small>
      <Form method="post" className="stack">
        <Notice feedback={actionData} />
        <Submit name="answer" value="allow" pending="Approving…">Allow and continue <ArrowRight size={18} /></Submit>
        <Submit name="answer" value="deny" pending="Declining…" className="secondary">Deny access</Submit>
      </Form>
    </>
  );
}
