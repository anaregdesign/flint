import { useLanguage } from "~/lib/client/usecase/localization";
import { Form, Link, useSearchParams } from "react-router";
import { ArrowUpRight, Fingerprint } from "lucide-react";
import { Notice } from "~/components/shared/Notice";
import { Submit } from "~/components/shared/Submit";
import { signIn, pathWithFlow } from "~/lib/client/usecase/authentication";
import type { Route } from "./+types/_auth.login";

export function clientAction({ request, url }: Route.ClientActionArgs) {
  return signIn(request.signal, url.searchParams.get("flow"));
}

export default function Login({ actionData }: Route.ComponentProps) {
  const { t } = useLanguage();
  const [query] = useSearchParams();
  const flow = query.get("flow");
  const select = query.get("select") === "1";
  return (
    <>
      <title>{t("Sign in") + " · Flint"}</title>
      <h1>{t(select ? "Choose an account" : "Welcome back")}</h1>
      <p>{t(select ? "Select the passkey for the account you want to use." :
        "Sign in to Flint with your fingerprint, face, device PIN or security key.")}</p>
      <Form method="post" className="stack">
        <Notice feedback={actionData} />
        <Submit pending="Waiting for your passkey…"><Fingerprint size={23} />{t("Sign in with a passkey")}</Submit>
      </Form>
      <Link className="button secondary" to={pathWithFlow("/signup", flow)}>
        {t("Create an account")} <ArrowUpRight size={18} />
      </Link>
      <p className="after">{t("Lost your passkey?")} <Link to={pathWithFlow("/recovery", flow)}>{t("Recover access")}</Link></p>
    </>
  );
}
