import { LanguageSwitch } from "~/components/shared/LanguageSwitch";
import { useLanguage } from "~/lib/client/usecase/localization";
import { Link, NavLink, Outlet } from "react-router";
import { LogOut } from "lucide-react";
import { account } from "~/lib/client/usecase/settings";
import { Brand } from "~/components/shared/Brand";
import type { Route } from "./+types/account";

export function clientLoader({ request }: Route.ClientLoaderArgs) {
  return account(request.signal);
}

export default function Account({ loaderData }: Route.ComponentProps) {
  const { t } = useLanguage();
  return (
    <div className="settings">
      <header>
        <Brand />
        <div className="tools">
          <LanguageSwitch />
          <Link className="plain" to="/logout"><LogOut size={18} /> {t("Sign out")}</Link>
        </div>
      </header>
      <main>
        <nav aria-label={t("Account")}>
          <NavLink end to="/account">{t("Account")}</NavLink>
          <NavLink to="profile">{t("Profile")}</NavLink>
          <NavLink to="passkeys">{t("Passkeys")}</NavLink>
          <NavLink to="sessions">{t("Sessions")}</NavLink>
          <NavLink to="apps">{t("Apps")}</NavLink>
          <NavLink to="clients">{t("Developers")}</NavLink>
        </nav>
        <Outlet context={loaderData} key={loaderData.id} />
      </main>
    </div>
  );
}
