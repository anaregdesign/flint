import { Fingerprint, RotateCcw } from "lucide-react";
import { useState } from "react";
import { Form } from "react-router";
import type { SMTPSettings } from "~/lib/client/infrastructure/api/smtp";
import { useLanguage } from "~/lib/client/usecase/localization";
import { mailText } from "~/lib/client/usecase/mailText";
import { Submit } from "../shared/Submit";
import styles from "./SMTPForm.module.css";

export function SMTPForm({ saved }: { saved: SMTPSettings }) {
  const { t, language, displayName } = useLanguage();
  const labels = mailText(language);
  const [host, setHost] = useState(saved.host);
  const [port, setPort] = useState(String(saved.port));
  const [user, setUser] = useState(saved.username);
  const [mode, setMode] = useState(saved.hasPassword ? "keep" : user ? "replace" : "clear");
  const changedLogin = mode === "keep" &&
    (host.trim() !== saved.host || Number(port) !== saved.port || user.trim() !== saved.username);

  return (
    <div className={styles.editor}>
      <Form method="post" autoComplete="off" className="stack">
        <input type="hidden" name="version" value={saved.version} />
        <section className="admin-record">
          <h2>{labels.sender}</h2>
          <div className="admin-fields">
            <label>{labels.from}
              <input name="from" type="email" required maxLength={254} defaultValue={saved.from} />
            </label>
            <label>{labels.name}
              <input name="display_name" defaultValue={saved.displayName} placeholder={displayName} />
            </label>
          </div>
          <p>{labels.fallback}</p>
        </section>
        <section className="admin-record">
          <h2>{labels.connection}</h2>
          <div className={styles.endpoint}>
            <label>{labels.host}
              <input name="host" value={host} onChange={e => setHost(e.target.value)} maxLength={253}
                autoCapitalize="none" spellCheck={false} required />
            </label>
            <label>{labels.port}
              <input name="port" type="number" min={1} max={65535} value={port}
                onChange={e => setPort(e.target.value)} required />
            </label>
            <label>{labels.tls}
              <select name="minimum_tls" defaultValue={saved.tls}>
                <option value="1.2">TLS 1.2</option>
                <option value="1.3">TLS 1.3</option>
              </select>
            </label>
          </div>
          <p>{labels.trust}</p>
        </section>
        <section className="admin-record">
          <label>{labels.login}
            <select name="password_action" value={mode} onChange={e => setMode(e.target.value)}>
              {saved.hasPassword && <option value="keep">{labels.keep}</option>}
              <option value="replace">{labels.replace}</option>
              <option value="clear">{labels.clear}</option>
            </select>
          </label>
          {mode !== "clear" && <div className="admin-fields">
            <label>{labels.username}
              <input name="username" value={user} onChange={e => setUser(e.target.value)}
                spellCheck={false} autoCapitalize="none" maxLength={254} required />
            </label>
            {mode === "replace" && <label>{labels.password}
              <input name="password" type="password" required autoComplete="new-password" maxLength={1024} />
            </label>}
          </div>}
          {changedLogin && <p className="danger" role="alert">{labels.changed}</p>}
          {saved.hasPassword && mode === "clear" && <p className="danger">{labels.clearHint}</p>}
        </section>
        <div className="admin-actions">
          <Submit name="intent" value="save" disabled={changedLogin} pending="Verifying…">
            <Fingerprint size={19} aria-hidden />{t("Verify and save")}
          </Submit>
        </div>
      </Form>
      {saved.overridden && <details className="admin-record">
        <summary>{labels.reset}</summary>
        <p>{labels.resetHint}</p>
        <Form method="post">
          <input type="hidden" name="version" value={saved.version} />
          <input type="hidden" name="password_action" value="reset" />
          <Submit name="intent" value="reset" pending="Verifying…" className="plain">
            <RotateCcw size={16} aria-hidden />{labels.restore}
          </Submit>
        </Form>
      </details>}
    </div>
  );
}
