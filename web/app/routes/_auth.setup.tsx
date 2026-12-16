import { Confirmation } from "~/components/authentication/Confirmation";
import { readLink } from "~/lib/client/infrastructure/browser/links";
import { verify } from "~/lib/client/usecase/authentication";
import type { Route } from "./+types/_auth.setup";

export function clientLoader() {
  return readLink("bootstrap");
}

// The fragment is consumed from the address bar exactly once, on entry.
export const shouldRevalidate = () => false;

export function clientAction({ request }: Route.ClientActionArgs) {
  return verify(request);
}

export default function Setup({ loaderData }: Route.ComponentProps) {
  return <Confirmation link={loaderData} setup />;
}
