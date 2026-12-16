import { Building2, Fingerprint, Mail, RotateCcw } from "lucide-react";
import { useState } from "react";
import { Form } from "react-router";
import type { SMTPSettings } from "~/lib/client/infrastructure/api/smtp";
import { useLanguage } from "~/lib/client/usecase/localization";
import { mailText } from "~/lib/client/usecase/mailText";
import { maxPEMBytes } from "~/lib/client/usecase/smtp";
import { Submit } from "../shared/Submit";
import styles from "./SMTPForm.module.css";

const presetHosts = { gmail: "smtp.gmail.com", workspace: "smtp-relay.gmail.com" };

function PEMInput({ name, label, required = true, onSelect }: {
  name: string; label: string; required?: boolean; onSelect?: (selected: boolean) => void;
}) {
  const { language } = useLanguage();
  const message = mailText(language).pem;
  return (
    <label>{label}
      <input type="file" name={name} accept=".pem,.crt,.cer,.key" required={required}
        onChange={({ currentTarget }) => {
          const file = currentTarget.files?.[0];
          currentTarget.setCustomValidity(file && (!file.size || file.size > maxPEMBytes) ? message : "");
          onSelect?.(!!file);
        }} />
    </label>
  );
}

export function SMTPForm({ saved }: { saved: SMTPSettings }) {
  const { t, language, displayName } = useLanguage();
  const labels = mailText(language);
  const [from, setFrom] = useState(saved.from);
  const [host, setHost] = useState(saved.host);
  const [port, setPort] = useState(String(saved.port));
  const [tlsMode, setTLSMode] = useState(saved.tlsMode);
  const [minimum, setMinimum] = useState(saved.tls);
  const [trust, setTrust] = useState(saved.trust);
  const [newCA, setNewCA] = useState(false);
  const [user, setUser] = useState(saved.username);
  const [mode, setMode] = useState(saved.hasPassword ? "keep" : user ? "replace" : "clear");
  const [method, setMethod] = useState(saved.authMethod);
  const [client, setClient] = useState(saved.hasClientCert ? "keep" : "clear");
  const [revision, setRevision] = useState(0);

  const relay = host.trim().toLowerCase();
  const gmail = relay === presetHosts.gmail;
  const sameRelay = host.trim() === saved.host && Number(port) === saved.port;
  const canKeepCA = sameRelay && saved.trust === "custom";
  const changed = !sameRelay || tlsMode !== saved.tlsMode || trust !== saved.trust || newCA;
  const changedLogin = mode === "keep" && (changed || user.trim() !== saved.username);
  const changedClient = client === "keep" && changed;
  // Discard unsubmitted credentials when the destination or trust changes.
  const credentialKey = JSON.stringify([host, port, tlsMode, trust, revision]);

  function applyPreset(preset: keyof typeof presetHosts) {
    setHost(presetHosts[preset]);
    setPort("587");
    setTLSMode("starttls");
    setMinimum("1.2");
    setTrust("system");
    setNewCA(false);
    setUser(preset === "gmail" ? from : "");
    setMethod("plain");
    setMode("replace");
    setClient("clear");
    setRevision(value => value + 1);
  }

  return (
    <div className={styles.editor}>
      <Form method="post" encType="multipart/form-data" autoComplete="off" className="stack">
        <input type="hidden" name="version" value={saved.version} />
        <section className="admin-record">
          <h2>{labels.sender}</h2>
          <div className="admin-fields">
            <label>{labels.from}
              <input name="from" type="email" required maxLength={254} value={from} onChange={e => {
                if (gmail && mode === "replace" && user === from) setUser(e.target.value);
                setFrom(e.target.value);
              }} />
            </label>
            <label>{labels.name}
              <input name="display_name" defaultValue={saved.displayName} placeholder={displayName} />
            </label>
          </div>
          <p>{labels.fallback}</p>
        </section>
        <section className="admin-record">
          <h2>{labels.connection}</h2>
          <div className="admin-actions">
            <button type="button" className="secondary" onClick={() => applyPreset("gmail")}>
              <Mail size={17} aria-hidden />{labels.gmail}
            </button>
            <button type="button" className="secondary" onClick={() => applyPreset("workspace")}>
              <Building2 size={17} aria-hidden />{labels.workspace}
            </button>
          </div>
          {relay === presetHosts.workspace && <p>{labels.workspaceHint}</p>}
          <div className={styles.endpoint}>
            <label>{labels.host}
              <input name="host" value={host} onChange={e => setHost(e.target.value)} maxLength={253}
                autoCapitalize="none" spellCheck={false} required />
            </label>
            <label>{labels.port}
              <input name="port" type="number" min={1} max={65535} value={port}
                onChange={e => setPort(e.target.value)} required />
            </label>
            <label>{labels.tlsMode}
              <select name="tls_mode" value={tlsMode} onChange={e => {
                const value = e.target.value;
                setTLSMode(value);
                if (port === "465" || port === "587") setPort(value === "implicit" ? "465" : "587");
              }}>
                <option value="starttls">STARTTLS</option>
                <option value="implicit">{labels.implicit}</option>
              </select>
            </label>
          </div>
          <div className="admin-fields">
            <label>{labels.tls}
              <select name="minimum_tls" value={minimum} onChange={e => setMinimum(e.target.value)}>
                <option value="1.2">TLS 1.2</option>
                <option value="1.3">TLS 1.3</option>
              </select>
            </label>
            <label>{labels.trust}
              <select name="trust" value={trust} onChange={e => {
                setTrust(e.target.value);
                setNewCA(false);
              }}>
                <option value="startup">{labels.startup}</option>
                <option value="system">{labels.system}</option>
                <option value="custom">{labels.custom}</option>
              </select>
            </label>
          </div>
          {trust === "custom" && <>
            {canKeepCA && !newCA && <input type="hidden" name="keep_ca" value="yes" />}
            <PEMInput name="ca_pem" label={labels.ca} required={!canKeepCA} onSelect={selected => {
              setNewCA(selected);
              setRevision(value => value + 1);
            }} />
            <p>{canKeepCA && labels.keepCA + " "}{labels.pem}</p>
          </>}
          <p>{labels.trustHint}</p>
        </section>
        <section className="admin-record">
          <div className="admin-fields">
            <label>{labels.login}
              <select name="password_action" value={mode} onChange={e => setMode(e.target.value)}>
                {saved.hasPassword && <option value="keep">{labels.keep}</option>}
                <option value="replace">{labels.replace}</option>
                <option value="clear">{labels.clear}</option>
              </select>
            </label>
            {mode !== "clear" && <label>{labels.method}
              <select name="auth_method" value={method} onChange={e => setMethod(e.target.value)}>
                <option value="plain">PLAIN</option>
                <option value="login">LOGIN</option>
              </select>
            </label>}
          </div>
          {mode !== "clear" && <div className="admin-fields">
            <label>{labels.username}
              <input name="username" value={user} onChange={e => setUser(e.target.value)}
                spellCheck={false} autoCapitalize="none" maxLength={254} required />
            </label>
            {mode === "replace" && <label>{labels.password}
              <input key={credentialKey} name="password" type="password" required autoComplete="new-password" maxLength={1024} />
            </label>}
          </div>}
          {gmail && <p>{labels.gmailHint}</p>}
          {changedLogin && <p className="danger" role="alert">{labels.changed}</p>}
          {saved.hasPassword && mode === "clear" && <p className="danger">{labels.clearHint}</p>}
          <label>{labels.client}
            <select name="client_cert_action" value={client} onChange={e => setClient(e.target.value)}>
              {saved.hasClientCert && <option value="keep">{labels.keepClient}</option>}
              <option value="replace">{labels.replaceClient}</option>
              <option value="clear">{labels.clearClient}</option>
            </select>
          </label>
          {client === "replace" && <>
            <div className="admin-fields" key={credentialKey}>
              <PEMInput name="client_cert_pem" label={labels.clientCert} />
              <PEMInput name="client_key_pem" label={labels.clientKey} />
            </div>
            <p>{labels.pem}</p>
          </>}
          {changedClient && <p className="danger" role="alert">{labels.changedClient}</p>}
          {saved.hasClientCert && client === "clear" && <p className="danger">{labels.clearClientHint}</p>}
        </section>
        <p>{labels.deliveryHint}</p>
        <div className="admin-actions">
          <Submit name="intent" value="save" disabled={changedLogin || changedClient} pending="Verifying…">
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
