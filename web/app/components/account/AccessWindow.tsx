import { useLanguage } from "~/lib/client/usecase/localization";

export function AccessWindow() {
  const { t } = useLanguage();
  return <small>{t("Participating apps may still allow reading for up to 60 seconds. Other apps set their own deadlines.")}</small>;
}
