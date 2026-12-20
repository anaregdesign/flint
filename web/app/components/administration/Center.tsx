import { useEffect, useRef, useState } from "react";
import { Link } from "react-router";
import { announcement, cases, review, type Deletion } from "~/lib/client/infrastructure/api/center";
import { publication } from "~/lib/client/infrastructure/api/terms";
import { languages } from "~/lib/client/infrastructure/browser/language";
import { useLanguage } from "~/lib/client/usecase/localization";
import { useCenterText } from "~/lib/client/usecase/centerText";
import { termsText } from "~/lib/client/usecase/termsText";
import { reauthenticate } from "~/lib/client/usecase/settings";
import { failure, type Feedback } from "~/lib/client/usecase/feedback";
import { Notice } from "../shared/Notice";
import { Time } from "../shared/Time";

// Load secondary admin tools only on explicit expansion. Keep drafts on
// failed writes, and require an explicit reload before a repeat attempt.
function usePanel() {
  const [feedback, setFeedback] = useState<Feedback>();
  const [busy, setBusy] = useState(false);
  const [expanded, setExpanded] = useState(false);
  const controller = useRef<AbortController | null>(null);
  useEffect(() => () => controller.current?.abort(), []);
  async function run(write: boolean, fn: (signal: AbortSignal) => Promise<void>) {
    if (busy) return;
    const next = new AbortController();
    controller.current = next;
    setBusy(true);
    setFeedback(undefined);
    try {
      await fn(next.signal);
      if (write) setFeedback({ message: "Change saved." });
    } catch (error) {
      if (!next.signal.aborted) setFeedback(failure(error, write
        ? "We couldn’t confirm this change. Check the current state before trying again."
        : "This service is temporarily unavailable. Please try again later."));
    } finally {
      setBusy(false);
    }
  }
  return { feedback, busy, expanded, setExpanded, run, blocked: busy || !!feedback?.error };
}

export function AnnouncementEditor() {
  const { language } = useLanguage();
  const label = useCenterText();
  const panel = usePanel();
  const [saved, setSaved] = useState<Awaited<ReturnType<typeof announcement>>>();
  const read = () => panel.run(false, async signal => setSaved(await announcement(signal)));
  return (
    <details onToggle={e => {
      if (e.currentTarget.open && !panel.expanded) {
        panel.setExpanded(true);
        void read();
      }
    }}>
      <summary>{label("announcement")}</summary>
      <div className="stack">
        <p>{label("publishing")}</p>
        <Notice feedback={panel.feedback} />
        {panel.feedback?.error && <button type="button" onClick={read}>{label("reload")}</button>}
        {saved && <form className="stack" key={saved.version} onSubmit={e => {
          e.preventDefault();
          const form = new FormData(e.currentTarget);
          void panel.run(true, async signal => {
            const texts = Object.fromEntries(Object.keys(languages).flatMap(code => {
              const text = String(form.get(code) ?? "");
              return text ? [[code, text]] : [];
            }));
            const content = publication({ texts, default_language: Object.keys(texts).length ? form.get("fallback") : "" });
            const proof = await reauthenticate(signal);
            setSaved(await announcement(signal, { ...content, version: saved.version, proof }));
          });
        }}>
          <fieldset className="stack" disabled={panel.blocked}>
            <label>{termsText(language).defaultLanguage}
              <select name="fallback" defaultValue={saved.default_language || language}>
                {Object.entries(languages).map(([code, name]) => <option key={code} value={code}>{name}</option>)}
              </select>
            </label>
            {Object.entries(languages).map(([code, name]) => <label key={code}>{name}
              <textarea lang={code} name={code} defaultValue={saved.texts[code as keyof typeof languages]} />
            </label>)}
            <small>{termsText(language).invalid}</small>
            <button type="submit">{label("update")}</button>
          </fieldset>
        </form>}
      </div>
    </details>
  );
}

const outcomes = ["pending", "follow-up", "confirmed"] as const;

export function DeletionRequests() {
  const { t } = useLanguage();
  const label = useCenterText();
  const panel = usePanel();
  const [data, setData] = useState<Awaited<ReturnType<typeof cases>>>();
  const read = (cursor?: string) => panel.run(false, async signal => setData(await cases(signal, cursor)));
  function update(target: Deletion, client_id: string, status: string) {
    void panel.run(true, async signal => {
      const proof = await reauthenticate(signal);
      const changed = await review(signal, { account: target.account, version: target.version, client_id, status, proof });
      setData(page => page && { ...page, items: page.items.map(row => row.id === changed.id ? changed : row).filter(row => !row.closed) });
    });
  }
  return (
    <details onToggle={e => {
      if (e.currentTarget.open && !panel.expanded) {
        panel.setExpanded(true);
        void read();
      }
    }}>
      <summary>{label("cases")}</summary>
      <div className="stack">
        <p>{label("reviews")}</p>
        <div className="admin-actions">
          <button type="button" className="secondary" disabled={panel.busy} onClick={() => read()}>{label("reload")}</button>
          {data?.cursor && <button type="button" disabled={panel.busy} onClick={() => read(data.cursor)}>{label("next")}</button>}
        </div>
        <Notice feedback={panel.feedback} />
        {data && !data.items.length && <p>{label("empty")}</p>}
        {data?.items.map(row => <fieldset className="stack" key={row.version} disabled={panel.blocked}>
          <legend><Time value={row.requested} /></legend>
          <code>{row.id}</code>
          {!row.deleted && <Link to={"/admin/users/" + encodeURIComponent(row.account)}>{row.account}</Link>}
          {row.services.map(service => <form key={service.id} className="admin-actions" onSubmit={e => {
            e.preventDefault();
            update(row, service.id, String(new FormData(e.currentTarget).get("status")));
          }}>
            <label><bdi>{service.id}</bdi>
              <select name="status" defaultValue={service.status}>
                {outcomes.map(value => <option key={value} value={value}>{label(value)}</option>)}
              </select>
            </label>
            <small><Time value={service.updated} /></small>
            <button type="submit" className="secondary">{label("verify")}</button>
          </form>)}
          <form className="admin-actions" onSubmit={e => {
            e.preventDefault();
            update(row, String(new FormData(e.currentTarget).get("client_id")), "pending");
          }}>
            <label>{t("Client ID")}<input required name="client_id" maxLength={128} /></label>
            <button type="submit" className="secondary">{label("add")}</button>
          </form>
          {row.deleted && row.services.every(item => item.status === "confirmed") && <form className="stack" onSubmit={e => {
            e.preventDefault();
            update(row, "", "close");
          }}>
            <div className="admin-checks"><label><input type="checkbox" required />{label("close")}</label></div>
            <button type="submit">{label("verify")}</button>
          </form>}
        </fieldset>)}
      </div>
    </details>
  );
}
