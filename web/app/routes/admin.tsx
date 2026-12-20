import { useState } from "react";
import { Link, NavLink, Outlet, isRouteErrorResponse } from "react-router";
import {
  ArrowLeft, Blocks, ChevronDown, History, KeyRound, LayoutDashboard, Mail, Send, Network, Palette,
  FileText, Settings2, ShieldCheck, UsersRound,
} from "lucide-react";
import { Brand } from "~/components/shared/Brand";
import { LanguageSwitch } from "~/components/shared/LanguageSwitch";
import { administrator } from "~/lib/client/usecase/administration";
import { useLanguage } from "~/lib/client/usecase/localization";
import { mailText } from "~/lib/client/usecase/mailText";
import { termsText } from "~/lib/client/usecase/termsText";
import type { Route } from "./+types/admin";
import "~/styles/administration.css";

const navigation = [
  ["", "Overview", LayoutDashboard],
  ["users", "Users", UsersRound],
  ["administrators", "Administrators", ShieldCheck],
  ["clients", "Clients", Blocks],
  ["sectors", "Sectors", Network],
  ["audit", "Audit log", History],
  ["mail", "Mail queue", Mail],
  ["smtp", null, Send],
  ["keys", "Signing keys", KeyRound],
  ["appearance", "Appearance", Palette],
  ["terms", null, FileText],
  ["system", "System", Settings2],
] as const;

export function clientLoader({ request }: Route.ClientLoaderArgs) {
  return administrator(request.signal);
}

export default function Administration({ loaderData }: Route.ComponentProps) {
  const { t, language } = useLanguage();
  const [open, setOpen] = useState(false);
  return (
    <div className="admin">
      <header>
        <Brand />
        <div className="tools">
          <LanguageSwitch />
          <Link className="plain" to="/account"><ArrowLeft size={16} />{t("Account")}</Link>
        </div>
      </header>
      <div className="admin-body">
        <aside>
          <strong><ShieldCheck size={19} />{t("Administration")}</strong>
          <button className="plain menu" type="button" aria-controls="admin-nav" aria-expanded={open}
            onClick={() => setOpen(!open)}>{t("Menu")}<ChevronDown size={17} /></button>
          <nav id="admin-nav" className={open ? "expanded" : ""} aria-label={t("Administration")}>
            {navigation.filter(([path]) => !loaderData.staff || (loaderData.staff === "support" ? path === "users" : loaderData.staff === path)).map(([path, title, Icon]) => (
              <NavLink key={path} to={path || "."} end={!path} onClick={() => setOpen(false)}>
                <Icon size={18} aria-hidden />
                {title ? t(title) : path === "terms" ? termsText(language).title : mailText(language).title}
              </NavLink>
            ))}
          </nav>
        </aside>
        <main className="stack"><Outlet context={loaderData} key={loaderData.id} /></main>
      </div>
    </div>
  );
}

export function ErrorBoundary({ error }: Route.ErrorBoundaryProps) {
  const { t, pageTitle } = useLanguage();
  const status = isRouteErrorResponse(error) ? error.status : 500;
  const title = t(status === 403 ? "Administrator access required" : "Page unavailable");
  return (
    <main className="error-page stack">
      <title>{pageTitle(title)}</title>
      <h1>{title}</h1>
      <p role="alert">{t(status === 403 ? "This account cannot open the administration pages."
        : status >= 500 ? "This service is temporarily unavailable. Please try again later."
        : "This record is unavailable. Refresh the list to see the latest changes.")}</p>
      <Link to="/account">{t("Go to your account")}</Link>
      <LanguageSwitch />
    </main>
  );
}
