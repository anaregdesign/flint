import { RequestLink } from "~/components/authentication/RequestLink";
import { sendLink } from "~/lib/client/usecase/authentication";
import type { Route } from "./+types/_auth.recovery";

export function clientAction({ request, url }: Route.ClientActionArgs) {
  return sendLink(request, "recovery", url.searchParams.get("flow"));
}

export default function Recovery({ actionData }: Route.ComponentProps) {
  return <RequestLink purpose="recovery" result={actionData} />;
}
