import { Directory } from "~/components/administration/Directory";
import { directory } from "~/lib/client/usecase/administration";
import type { Route } from "./+types/admin.users";

export function clientLoader({ request }: Route.ClientLoaderArgs) {
  return directory(request.signal, false);
}

export async function clientAction({ request }: Route.ClientActionArgs) {
  return directory(request.signal, false, await request.formData());
}

export const shouldRevalidate = () => false;

export default function Users({ loaderData, actionData }: Route.ComponentProps) {
  return <Directory data={actionData ?? loaderData} />;
}
