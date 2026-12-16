import { useLanguage } from "~/lib/client/usecase/localization";
import { Link } from "react-router";
import { BrandMark } from "./BrandMark";

export function Brand() {
  const { t, displayName } = useLanguage();
  return (
    <Link to="/" className="brand" aria-label={t("{service} home")}>
      <BrandMark />
      <bdi>{displayName}</bdi>
    </Link>
  );
}
