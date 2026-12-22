import { useEffect, useState } from "react";
import { type ShouldRevalidateFunctionArgs, Links, Meta, Outlet, Scripts, useLocation, useRouteLoaderData } from "react-router";
import { LoaderCircle } from "lucide-react";
import { defaultTheme } from "~/lib/client/infrastructure/api/appearance";
import { initialAppearance } from "~/lib/client/usecase/appearance";
import { initialLanguage, LanguageContext, useLanguage } from "~/lib/client/usecase/localization";
import { rememberLanguage, type Language } from "~/lib/client/infrastructure/browser/language";
import { LanguageSwitch } from "~/components/shared/LanguageSwitch";
import type { Route } from "./+types/root";
import "@fontsource-variable/dm-sans";
import "./styles/app.css";

export async function clientLoader({ request }: Route.ClientLoaderArgs) {
  const [language, appearance] = await Promise.all([
    initialLanguage(request.signal), initialAppearance(request.signal),
  ]);
  return { language, appearance };
}

// Reload the shared presentation on entry and after a confirmed change.
export function shouldRevalidate({ nextUrl, formMethod, actionResult }: ShouldRevalidateFunctionArgs) {
  return nextUrl.pathname === "/admin/appearance" && (!formMethod || !!actionResult?.message);
}

export function Layout({ children }: { children: React.ReactNode }) {
  const initial = useRouteLoaderData<typeof clientLoader>("root");
  const [choice, setChoice] = useState<Language>();
  const language = choice ?? initial?.language ?? "en";
  function choose(next: Language) {
    rememberLanguage(next);
    setChoice(next);
  }

  return (
    <html lang={language} data-theme={initial?.appearance?.theme ?? defaultTheme}>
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
        <LanguageContext.Provider value={{ language, choose, appearance: initial?.appearance }}>{children}</LanguageContext.Provider>
        <noscript>
          <p lang="en">Enable JavaScript to continue.</p>
          <p lang="ja">JavaScript を有効にしてください。</p>
          <p lang="es">Activa JavaScript para continuar.</p>
          <p lang="fr">Activez JavaScript pour continuer.</p>
        </noscript>
        <Scripts />
      </body>
    </html>
  );
}

export function HydrateFallback() {
  const { t } = useLanguage();
  return (
    <main className="loading" role="status" aria-label={t("Loading…")}>
      <title>flint</title>
      <LoaderCircle className="spin" aria-hidden />
    </main>
  );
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
  const { t, pageTitle } = useLanguage();
  return (
    <main className="error-page stack">
      <title>{pageTitle(t("Unable to open page"))}</title>
      <h1>{t("Page unavailable")}</h1>
      <p>{t("Check your connection and try again. If you came from an app, restart sign-in there.")}</p>
      <a href="/login">{t("Return to sign in")}</a>
      <LanguageSwitch />
    </main>
  );
}
