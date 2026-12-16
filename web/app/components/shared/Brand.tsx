import { useLanguage } from "~/lib/client/usecase/localization";
import { Link } from "react-router";

export function Brand() {
  const { t } = useLanguage();
  return (
    <Link to="/" className="brand" aria-label={t("Flint home")}>
      <img alt="" width="37" height="37" src="/favicon.svg" />
      Flint
    </Link>
  );
}
