import { InvitationGate } from "~/components/authentication/AccessOptions";
import { RequestLink } from "~/components/authentication/RequestLink";
import { AppContext } from "~/components/authentication/AppContext";
import { appContext, sendLink } from "~/lib/client/usecase/authentication";
import type { Route } from "./+types/_auth.signup";

export const clientLoader = appContext;

export function clientAction({ request, url }: Route.ClientActionArgs) {
  return sendLink(request, "signup", url.searchParams.get("flow"));
}

export default function Signup({ loaderData, actionData }: Route.ComponentProps) {
  return <AppContext app={loaderData}><InvitationGate><RequestLink purpose="signup" result={actionData} /></InvitationGate></AppContext>;
}
