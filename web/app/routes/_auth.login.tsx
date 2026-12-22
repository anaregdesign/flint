import { SignInInstructions } from "~/components/authentication/SignInInstructions";
import { LoginOptions } from "~/components/authentication/AccessOptions";
import { useLanguage } from "~/lib/client/usecase/localization";
import { Form, Link, useSearchParams } from "react-router";
import { ArrowUpRight, Fingerprint } from "lucide-react";
import { Notice } from "~/components/shared/Notice";
import { Submit } from "~/components/shared/Submit";
import { clearLegacyLoginEmails } from "~/lib/client/infrastructure/browser/loginEmails";
import { appContext, signIn, pathWithFlow } from "~/lib/client/usecase/authentication";
import { AppContext } from "~/components/authentication/AppContext";
import type { Route } from "./+types/_auth.login";

export function clientLoader(args: Route.ClientLoaderArgs) {
  clearLegacyLoginEmails();
  return appContext(args);
}

export function clientAction({ request, url }: Route.ClientActionArgs) {
  return signIn(request, url.searchParams.get("flow"));
}

export default function Login({ loaderData, actionData }: Route.ComponentProps) {
  const { t, pageTitle } = useLanguage();
  const [query] = useSearchParams();
  const flow = query.get("flow");
  const select = query.get("select") === "1";
  return (
    <AppContext app={loaderData}>
      <title>{pageTitle(t("Sign in"))}</title>
      <h1>{t(select ? "Choose an account" : "Welcome back")}</h1>
      {select ? <p>{t("Select the passkey for the account you want to use.")}</p> : <SignInInstructions />}
      <Form method="post" className="stack">
        <Notice feedback={actionData} />
        <Submit pending="Waiting for your passkey…"><Fingerprint size={23} />{t("Sign in with a passkey")}</Submit>
      </Form>
      <LoginOptions />
      <Link className="button secondary" to={pathWithFlow("/signup", flow)}>
        {t("Create an account")} <ArrowUpRight size={18} />
      </Link>
      <p className="after">{t("Lost your passkey?")} <Link to={pathWithFlow("/recovery", flow)}>{t("Recover access")}</Link></p>
    </AppContext>
  );
}
