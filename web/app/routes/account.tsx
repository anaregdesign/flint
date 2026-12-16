import { Link, NavLink, Outlet } from "react-router";
import { LogOut } from "lucide-react";
import { account } from "~/lib/client/usecase/settings";
import { Brand } from "~/components/shared/Brand";
import type { Route } from "./+types/account";

export function clientLoader({ request }: Route.ClientLoaderArgs) {
  return account(request.signal);
}

export default function Account({ loaderData }: Route.ComponentProps) {
  return (
    <div className="settings">
      <header>
        <Brand />
        <Link className="plain" to="/logout"><LogOut size={18} /> Sign out</Link>
      </header>
      <main>
        <nav aria-label="Account">
          <NavLink end to="/account">Account</NavLink>
          <NavLink to="profile">Profile</NavLink>
          <NavLink to="passkeys">Passkeys</NavLink>
          <NavLink to="apps">Apps</NavLink>
        </nav>
        <Outlet context={loaderData} key={loaderData.id} />
      </main>
    </div>
  );
}
