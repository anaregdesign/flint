import { useState } from "react";
import { Form, useNavigation } from "react-router";
import { Check, Fingerprint, RotateCcw } from "lucide-react";
import { Notice } from "../shared/Notice";
import { Submit } from "../shared/Submit";
import { themes, type Appearance, type Theme } from "~/lib/client/infrastructure/api/appearance";
import { maxNameLength, normalizeDisplayName } from "~/lib/client/usecase/appearance";
import { useLanguage, type Message } from "~/lib/client/usecase/localization";
import type { Feedback } from "~/lib/client/usecase/feedback";
import { SignInPreview } from "./SignInPreview";
import styles from "./AppearanceEditor.module.css";

const names = {
  mono: "Monochrome", night: "Night", dawn: "Dawn", harbor: "Harbor", sakura: "Sakura",
} satisfies Record<Theme, Message>;

type Props = { saved: Appearance; feedback?: Feedback };

export function AppearanceEditor({ saved, feedback }: Props) {
  const { t } = useLanguage();
  const [name, setName] = useState(saved.displayName);
  const [theme, setTheme] = useState(saved.theme);
  const busy = useNavigation().state !== "idle";
  const normalized = normalizeDisplayName(name);
  const changed = normalized !== saved.displayName || theme !== saved.theme;
  const reset = () => {
    setName(saved.displayName);
    setTheme(saved.theme);
  };
  return (
    <Form method="post" className={styles.editor} autoComplete="off">
      <input type="hidden" name="version" value={saved.version} />
      <div className={styles.controls}>
        <div>
          <div className={styles.title}>
            <label htmlFor="displayName">{t("Display name")}</label>
            <small>{[...name.trim()].length} / {maxNameLength}</small>
          </div>
          <input name="display_name" id="displayName" dir="auto" value={name} required
            readOnly={busy} aria-invalid={!normalized} aria-describedby="nameHelp"
            onChange={event => setName(event.target.value)} />
          <small id="nameHelp" className={normalized ? undefined : "danger"}>
            {t(normalized ? "Shown on sign-in pages, in emails and when creating passkeys."
              : "Enter a visible name of up to 64 characters.")}
          </small>
        </div>
        <fieldset className={styles.choices} disabled={busy}>
          <legend>{t("Theme")}</legend>
          <div className={styles.options}>
            {themes.map(id => (
              <label key={id} className={styles.option}>
                <input type="radio" name="theme" value={id} checked={theme === id}
                  onChange={() => setTheme(id)} />
                <span data-theme={id} aria-hidden className={styles.swatch}><i /><i /><i /></span>
                <span className={styles.caption}>
                  {t(names[id])}
                  {id === theme && <Check size={17} aria-hidden />}
                </span>
              </label>
            ))}
          </div>
        </fieldset>
      </div>
      <SignInPreview name={normalized || saved.displayName} theme={theme} />
      <div className={styles.save}>
        {!busy && (!changed || feedback?.error) && <Notice feedback={feedback} />}
        <div className="admin-actions">
          <Submit disabled={!normalized || !changed} pending="Verifying…">
            <Fingerprint size={19} aria-hidden />{t("Verify and save")}
          </Submit>
          <button type="button" className="plain" onClick={reset}
            disabled={busy || name === saved.displayName && theme === saved.theme}>
            <RotateCcw size={16} aria-hidden />{t("Discard changes")}
          </button>
        </div>
      </div>
    </Form>
  );
}
