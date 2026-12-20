import { RecoverByCode } from "~/components/authentication/AccessOptions";
import { RequestLink } from "~/components/authentication/RequestLink";
import { AppContext } from "~/components/authentication/AppContext";
import { appContext, sendLink } from "~/lib/client/usecase/authentication";
import type { Route } from "./+types/_auth.recovery";

export const clientLoader = appContext;

export function clientAction({ request, url }: Route.ClientActionArgs) {
  return sendLink(request, "recovery", url.searchParams.get("flow"));
}

export default function Recovery({ loaderData, actionData }: Route.ComponentProps) {
  return <AppContext app={loaderData}><RequestLink purpose="recovery" result={actionData} /><RecoverByCode /></AppContext>;
}
