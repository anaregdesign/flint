import { RefreshCw } from "lucide-react";
import type { Publication } from "~/lib/client/infrastructure/api/terms";
import { languages, type Language } from "~/lib/client/infrastructure/browser/language";
import { useLanguage } from "~/lib/client/usecase/localization";
import { standardTerms } from "~/lib/client/usecase/standardTerms";
import type { useRegistrationTerms } from "~/lib/client/usecase/terms";
import { termsText } from "~/lib/client/usecase/termsText";
import styles from "./Terms.module.css";

export function Terms({ language, publication, preview }: {
  language: Language;
  publication: Publication;
  preview?: boolean;
}) {
  const { displayName } = useLanguage();
  const labels = termsText(language);
  const { texts, default_language: fallback } = publication;
  const actual = texts[language] || !fallback ? language : fallback;
  const body = fallback ? texts[actual] : standardTerms(language, displayName);
  return (
    <div className={styles.policy} lang={language}>
      <p>{labels.purpose}</p>
      <p>{labels.profile}</p>
      <details open={preview}>
        <summary>{labels.title}</summary>
        {actual !== language && <p>{labels.showing} <strong lang={actual}>{languages[actual]}</strong></p>}
        <div key={actual} role="region" aria-label={labels.title} lang={actual} tabIndex={0}
          className={styles.body}>{body}</div>
      </details>
    </div>
  );
}

export function RegistrationTerms({ terms, retry }: ReturnType<typeof useRegistrationTerms>) {
  const { language, t } = useLanguage();
  if (terms) return <Terms language={language} publication={terms} />;
  if (terms === undefined) return <small role="status">{t("Loading…")}</small>;
  const labels = termsText(language);
  return (
    <div className={styles.policy}>
      <p role="alert">{labels.unavailable}</p>
      <button type="button" className="plain" onClick={retry}><RefreshCw size={16} />{labels.retry}</button>
    </div>
  );
}
