import { useEffect, useState } from "react";
import { Links, Meta, Outlet, Scripts, useLocation, useRouteLoaderData } from "react-router";
import { LoaderCircle } from "lucide-react";
import { initialLanguage, LanguageContext, useLanguage } from "~/lib/client/usecase/localization";
import { rememberLanguage, type Language } from "~/lib/client/infrastructure/browser/language";
import { LanguageSwitch } from "~/components/shared/LanguageSwitch";
import type { Route } from "./+types/root";
import "@fontsource-variable/dm-sans";
import "@fontsource-variable/newsreader";
import "./styles/app.css";

export function clientLoader({ request }: Route.ClientLoaderArgs) {
  return initialLanguage(request.signal);
}

export const shouldRevalidate = () => false;

export function Layout({ children }: { children: React.ReactNode }) {
  const initial = useRouteLoaderData<typeof clientLoader>("root");
  const [choice, setChoice] = useState<Language>();
  const language = choice ?? initial ?? "en";
  function choose(next: Language) {
    rememberLanguage(next);
    setChoice(next);
  }

  return (
    <html lang={language}>
      <head>
        <meta charSet="utf-8" />
        <meta name="viewport" content="width=device-width, initial-scale=1" />
        <meta name="referrer" content="no-referrer" />
        <meta name="robots" content="noindex,nofollow" />
        <link rel="icon" href="/favicon.svg" type="image/svg+xml" />
        <Meta />
        <Links />
      </head>
      <body>
        <LanguageContext.Provider value={{ language, choose }}>{children}</LanguageContext.Provider>
        <noscript>Enable JavaScript to use Flint. Flint の利用には JavaScript を有効にしてください。</noscript>
        <Scripts />
      </body>
    </html>
  );
}

export function HydrateFallback() {
  return <main className="loading" role="status"><LoaderCircle className="spin" /> Flint</main>;
}

export default function App() {
  const { pathname } = useLocation();
  useEffect(() => {
    window.scrollTo(0, 0);
    const title = document.querySelector("h1");
    title?.setAttribute("tabindex", "-1");
    title?.focus({ preventScroll: true });
  }, [pathname]);
  return <Outlet />;
}

export function ErrorBoundary() {
  const { t } = useLanguage();
  return (
    <main className="error-page stack">
      <title>{t("Unable to open page") + " · Flint"}</title>
      <h1>{t("Page unavailable")}</h1>
      <p>{t("Check your connection and try again. If you came from an app, restart sign-in there.")}</p>
      <a href="/login">{t("Return to sign in")}</a>
      <LanguageSwitch />
    </main>
  );
}
