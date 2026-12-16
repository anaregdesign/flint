import { useState } from "react";
import { Form, useNavigation } from "react-router";
import { FilePenLine, Fingerprint, RotateCcw } from "lucide-react";
import { maxTermsBytes, termsBytes, validTerms, type AdminTerms, type Publication } from "~/lib/client/infrastructure/api/terms";
import { isLanguage, languages, type Language } from "~/lib/client/infrastructure/browser/language";
import type { Feedback } from "~/lib/client/usecase/feedback";
import { useLanguage } from "~/lib/client/usecase/localization";
import { standardTerms } from "~/lib/client/usecase/standardTerms";
import { termsText } from "~/lib/client/usecase/termsText";
import { Notice } from "../shared/Notice";
import { Submit } from "../shared/Submit";
import { Terms } from "../shared/Terms";
import styles from "./TermsEditor.module.css";

const codes = Object.keys(languages).filter(isLanguage);
const standard: Publication = { default_language: "", texts: {} };

export function TermsEditor({ saved, feedback }: { saved: AdminTerms; feedback?: Feedback }) {
  const { t, displayName, language } = useLanguage();
  const labels = termsText(language);
  const [active, setActive] = useState(language);
  const [fallback, setFallback] = useState(saved.default_language);
  const [texts, setTexts] = useState(saved.texts);
  const body = texts[active] ?? "";
  const busy = useNavigation().state !== "idle";
  const changed = fallback !== saved.default_language || codes.some(code => texts[code] !== saved.texts[code]);
  const invalid = codes.filter(code => {
    const value = texts[code];
    return value ? !validTerms(value) : code === fallback;
  });

  function edit(value: string) {
    const next = { ...texts };
    if (value) next[active] = value;
    else delete next[active];
    setTexts(next);
  }

  function status(code: Language) {
    if (!fallback) return labels.standard;
    return texts[code] ? labels.custom : labels.fallback;
  }

  // Publish one complete edition. Only copy a standard translation when
  // explicitly requested, never as an implicit fallback for a custom edition.
  const draft = { default_language: fallback, texts };
  return (
    <div className="stack">
      <Form method="post" className={styles.editor} autoComplete="off">
        <input type="hidden" name="version" value={saved.version} />
        <input type="hidden" name="publication" value={JSON.stringify(draft)} />
        <div className="stack">
          <label>{labels.language}
            <select name="language" value={active} disabled={busy} onChange={event => {
              if (isLanguage(event.target.value)) setActive(event.target.value);
            }}>
              {codes.map(code => <option key={code} value={code}>{languages[code]} · {status(code)}</option>)}
            </select>
          </label>
          {fallback && <>
            <label>{labels.defaultLanguage}
              <select name="fallback" value={fallback} disabled={busy} onChange={event => {
                if (isLanguage(event.target.value)) setFallback(event.target.value);
              }}>
                {codes.map(code =>
                  <option key={code} value={code} lang={code} disabled={!texts[code]}>{languages[code]}</option>)}
              </select>
            </label>
            <p>{labels.guidance}</p>
            <div>
              <div className="admin-heading">
                <label htmlFor="terms-body">{labels.body}</label>
                <small id="terms-size">{termsBytes(body)} / {maxTermsBytes} B</small>
              </div>
              <textarea id="terms-body" key={active} lang={active} rows={13} value={body} readOnly={busy}
                onChange={event => edit(event.target.value)} dir="auto" aria-invalid={invalid.includes(active)}
                aria-describedby="terms-size" />
            </div>
          </>}
          {!body && <button type="button" className="secondary" disabled={busy} onClick={() => {
            if (!fallback) setFallback(active);
            edit(standardTerms(active, displayName));
          }}>
            <FilePenLine size={18} aria-hidden />{labels.edit}
          </button>}
          {invalid.length > 0 && <p role="alert" className="danger">
            {labels.invalid} ({invalid.map(code => languages[code]).join(", ")})
          </p>}
        </div>
        <div className={styles.preview}>
          <h3>{labels.preview}</h3>
          {(!fallback || texts[fallback]) && <Terms language={active} publication={draft} preview />}
        </div>
        <div className={styles.actions}>
          {!busy && (!changed || feedback?.error) && <Notice feedback={feedback} />}
          {fallback && <div className="admin-actions">
            <Submit name="intent" value="save" disabled={!changed || !!invalid.length} pending="Verifying…">
              <Fingerprint size={19} aria-hidden />{t("Verify and save")}
            </Submit>
            <button type="button" className="plain" disabled={busy || !changed} onClick={() => {
              setTexts(saved.texts);
              setFallback(saved.default_language);
            }}>
              <RotateCcw size={16} aria-hidden />{t("Discard changes")}
            </button>
          </div>}
        </div>
      </Form>
      {saved.default_language && <details>
        <summary>{labels.reset}</summary>
        <Form method="post" className="stack">
          <input type="hidden" name="version" value={saved.version} />
          <input type="hidden" name="publication" value={JSON.stringify(standard)} />
          <p>{labels.resetHint}</p>
          <div className="admin-actions">
            <Submit className="secondary" name="intent" value="restore" pending="Verifying…">
              <RotateCcw size={16} aria-hidden />{labels.restore}
            </Submit>
          </div>
        </Form>
      </details>}
    </div>
  );
}
