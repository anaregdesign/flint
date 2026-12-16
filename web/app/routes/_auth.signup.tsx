import { RequestLink } from "~/components/authentication/RequestLink";
import { sendLink } from "~/lib/client/usecase/authentication";
import type { Route } from "./+types/_auth.signup";

export function clientAction({ request, url }: Route.ClientActionArgs) {
  return sendLink(request, "signup", url.searchParams.get("flow"));
}

export default function Signup({ actionData }: Route.ComponentProps) {
  return <RequestLink purpose="signup" result={actionData} />;
}
