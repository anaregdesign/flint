import { Languages } from "lucide-react";
import { useLanguage } from "~/lib/client/usecase/localization";

export function LanguageSwitch() {
  const { japanese, choose } = useLanguage();
  const next = japanese ? "en" : "ja";
  return (
    <button className="plain" type="button" lang={next} onClick={() => choose(next)}>
      <Languages size={17} aria-hidden />{japanese ? "English" : "日本語"}
    </button>
  );
}
