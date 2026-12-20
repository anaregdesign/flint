import { useOutletContext } from "react-router";
import { DeletionRequests } from "~/components/administration/Center";
import { Invite } from "~/components/administration/Invite";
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
  const { staff } = useOutletContext<{ staff: string }>();
  return <><Directory data={actionData ?? loaderData} />{!staff && <><Invite /><DeletionRequests /></>}</>;
}
