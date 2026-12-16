import { Directory } from "~/components/administration/Directory";
import { directory } from "~/lib/client/usecase/administration";
import type { Route } from "./+types/admin.administrators";

export function clientLoader({ request }: Route.ClientLoaderArgs) {
  return directory(request.signal, true);
}

export async function clientAction({ request }: Route.ClientActionArgs) {
  return directory(request.signal, true, await request.formData());
}

export const shouldRevalidate = () => false;

export default function Administrators({ loaderData, actionData }: Route.ComponentProps) {
  return <Directory data={actionData ?? loaderData} administrators />;
}
