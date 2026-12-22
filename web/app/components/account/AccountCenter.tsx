import { useEffect, useRef, useState } from "react";
import { Link } from "react-router";
import { Download, Fingerprint } from "lucide-react";
import { center, support, acceptTerms, protectedRequest } from "~/lib/client/infrastructure/api/center";
import { downloadAccount } from "~/lib/client/infrastructure/browser/download";
import { AcceptedTerms } from "./AcceptedTerms";
import { useLanguage } from "~/lib/client/usecase/localization";
import { useCenterText } from "~/lib/client/usecase/centerText";
import { reauthenticate } from "~/lib/client/usecase/settings";
import { failure, type Feedback } from "~/lib/client/usecase/feedback";
import { Notice } from "../shared/Notice";
import { Terms } from "../shared/Terms";
import { Time } from "../shared/Time";

export function SupportLink() {
  const label = useCenterText();
  const [url, setURL] = useState<string>();
  useEffect(() => {
    const controller = new AbortController();
    support(controller.signal).then(setURL).catch(() => {});
    return () => controller.abort();
  }, []);
  return url && <a href={url} rel="noreferrer">{label("help")}</a>;
}

type Data = Awaited<ReturnType<typeof center>>;

export function AccountCenter({ account, onAccept }: { account?: string; onAccept?: () => void }) {
  const { t, language } = useLanguage();
  const label = useCenterText();
  const [data, setData] = useState<Data>();
  const [attempt, setAttempt] = useState(0);
  const [feedback, setFeedback] = useState<Feedback>();
  const [busy, setBusy] = useState(false);
  const operation = useRef<AbortController | null>(null);
  useEffect(() => {
    const controller = new AbortController();
    operation.current = controller;
    const { signal } = controller;
    center(signal).then(value => {
      if (signal.aborted) return;
      if (account && value.account !== account) throw new Error();
      setData(value);
      if (!value.required) onAccept?.();
    }).catch(() => {
      if (!signal.aborted) setFeedback({ error: "This service is temporarily unavailable. Please try again later." });
    });
    return () => controller.abort();
  }, [attempt, account, onAccept]);

  async function submit(action: "export" | "request-deletion" | "accept-terms") {
    const signal = operation.current?.signal;
    if (!signal || signal.aborted || !data || busy) return;
    setFeedback(undefined);
    setBusy(true);
    try {
      if (action === "accept-terms") {
        const actualLanguage = data.terms.texts[language] ? language : data.terms.default_language;
        await acceptTerms(signal, data.account, data.terms.version, actualLanguage);
        setData(undefined);
        onAccept?.();
      } else {
        const proof = await reauthenticate(signal);
        const result = await protectedRequest(signal, action, proof, data.account);
        if (action === "export") {
          downloadAccount(result);
          return;
        }
        setData(undefined);
      }
      setFeedback({ message: "Change saved." });
      setAttempt(v => v + 1);
    } catch (error) {
      setFeedback(failure(error, "We couldn’t confirm this change. Check the current state before trying again."));
    } finally { setBusy(false); }
  }

  const status = <>
    <Notice feedback={feedback} />
    {feedback?.error && <button type="button" className="secondary" onClick={() => {
      setFeedback(undefined);
      setData(undefined);
      setAttempt(v => v + 1);
    }}>{label("reload")}</button>}
  </>;
  if (!data) return feedback ? status : <small role="status">{t("Loading…")}</small>;
  const { notice, required, terms, deletion } = data;
  const display = notice.texts[language] ? language : notice.default_language;
  return (
    <>
      {display && <section className="stack">
        <h2>{label("announcement")}</h2>
        <p lang={display} dir="auto" style={{ whiteSpace: "pre-wrap" }}>{notice.texts[display]}</p>
      </section>}
      {required && <section className="stack" key={terms.version}>
        <strong>{label("terms")}</strong>
        <Terms language={language} publication={terms} preview />
        <button type="button" disabled={busy || !!feedback?.error} onClick={() => submit("accept-terms")}>{label("accept")}</button>
      </section>}
      {data.accepted && !onAccept && <AcceptedTerms key={data.accepted.version}
        account={data.account} latest={data.accepted} />}
      {status}
      {!onAccept && <>
        <section className="stack">
          <h2>{label("export")}</h2>
          <p>{label("contents")}</p>
          <button type="button" className="secondary" disabled={busy} onClick={() => submit("export")}>
            <Download size={18} />{label("export")}
          </button>
        </section>
        <section className="stack">
          <h2>{t("Account deletion")}</h2>
          <Link to="/account/apps">{t("Review connected apps")}</Link>
          <p>{t("Deleting this ID ends access across apps. Check older or disconnected apps too. Export your data and transfer ownership of articles and other work first.")}</p>
          <p>{t("Deleting this account permanently disables sign-in for every application you registered as a developer.")}</p>
          <p>{t("Contact your {service} administrator to request deletion. Creating another account with this address will give you a new identity.")}</p>
          {deletion ? <>
            <strong>{label("pending")} · <Time value={deletion.requested} /></strong>
            <code>{deletion.id}</code>
            {deletion.services.map(service => <p key={service.id}>
              <bdi>{service.id}</bdi> · {label(service.status)} · <Time value={service.updated} />
            </p>)}
          </> : <form className="stack" onSubmit={event => {
            event.preventDefault();
            void submit("request-deletion");
          }}>
            <label className="security-heading">
              <input type="checkbox" required /><span>{label("confirm")}</span>
            </label>
            <button disabled={busy || !!feedback?.error || feedback?.pending} type="submit" className="secondary danger">
              <Fingerprint size={18} />{label("request")}
            </button>
          </form>}
        </section>
      </>}
    </>
  );
}
