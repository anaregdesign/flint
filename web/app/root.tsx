import { useEffect } from "react";
import { Links, Meta, Outlet, Scripts, useLocation } from "react-router";
import { LoaderCircle } from "lucide-react";
import "@fontsource-variable/dm-sans";
import "@fontsource-variable/newsreader";
import "./styles/app.css";

export function Layout({ children }: { children: React.ReactNode }) {
  return (
    <html lang="en">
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
        {children}
        <noscript>To use passkeys with Flint, enable JavaScript and refresh this page.</noscript>
        <Scripts />
      </body>
    </html>
  );
}

export function HydrateFallback() {
  return <main className="loading" role="status"><LoaderCircle className="spin" /> Opening Flint…</main>;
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
  return (
    <main className="error-page stack">
      <title>Unable to open page · Flint</title>
      <h1>Page unavailable</h1>
      <p>Check your connection and try again. If you came from an app, restart sign-in there.</p>
      <a href="/login">Return to sign in</a>
    </main>
  );
}
