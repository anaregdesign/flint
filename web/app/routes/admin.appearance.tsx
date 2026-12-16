import { Link } from "react-router";
import { AppearanceEditor } from "~/components/administration/AppearanceEditor";
import { saveAppearance } from "~/lib/client/usecase/appearance";
import { useLanguage } from "~/lib/client/usecase/localization";
import type { Route } from "./+types/admin.appearance";

export function clientAction({ request }: Route.ClientActionArgs) {
  return saveAppearance(request);
}

export default function Appearance({ actionData }: Route.ComponentProps) {
  const { t, appearance, pageTitle } = useLanguage();
  return (
    <>
      <title>{pageTitle(t("Appearance"))}</title>
      <h1>{t("Appearance")}</h1>
      {appearance
        ? <AppearanceEditor key={appearance.version} saved={appearance} feedback={actionData} />
        : <>
            <p role="alert">{t("Couldn’t load the current appearance.")}</p>
            <Link to="/admin/appearance" reloadDocument>{t("Refresh")}</Link>
          </>}
    </>
  );
}
