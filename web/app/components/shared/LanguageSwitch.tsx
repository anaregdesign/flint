import { Languages } from "lucide-react";
import { isLanguage, languages } from "~/lib/client/infrastructure/browser/language";
import { useLanguage } from "~/lib/client/usecase/localization";

export function LanguageSwitch() {
  const { language, choose, t } = useLanguage();
  return (
    <span className="plain language-switch">
      <Languages size={17} aria-hidden />
      <select data-language="" value={language} aria-label={t("Display language")}
        onChange={event => {
          const next = event.currentTarget.value;
          if (isLanguage(next)) choose(next);
        }}>
        {Object.entries(languages).map(([tag, name]) =>
          <option key={tag} value={tag} lang={tag}>{name}</option>)}
      </select>
    </span>
  );
}
