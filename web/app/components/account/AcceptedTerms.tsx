import { useEffect, useRef, useState } from "react";
import { acceptedEdition } from "~/lib/client/infrastructure/api/center";
import { languages } from "~/lib/client/infrastructure/browser/language";
import { useCenterText } from "~/lib/client/usecase/centerText";
import { useLanguage } from "~/lib/client/usecase/localization";
import { Time } from "../shared/Time";

type Edition = Awaited<ReturnType<typeof acceptedEdition>>;

// Read one edition at a time. Keep only the translation the user saw and
// the references needed to go back or restart at their latest acceptance.
export function AcceptedTerms({ account, latest }: { account: string; latest: { version: string; at: string } }) {
  const label = useCenterText();
  const { t } = useLanguage();
  const [saved, setSaved] = useState<Edition>();
  const [busy, setBusy] = useState(false);
  const [failed, setFailed] = useState(false);
  const controller = useRef<AbortController | null>(null);
  useEffect(() => () => controller.current?.abort(), []);

  async function load(version: string) {
    if (busy) return;
    const next = new AbortController();
    controller.current = next;
    setBusy(true);
    setFailed(false);
    try {
      setSaved(await acceptedEdition(next.signal, account, version));
    } catch {
      setFailed(true);
    } finally { setBusy(false); }
  }

  return (
    <details onToggle={e => {
      if (e.currentTarget.open && !saved && !busy) void load(latest.version);
    }}>
      <summary>{label("accepted")} <Time value={latest.at} /></summary>
      <section className="stack">
        {busy && <small role="status">{t("Loading…")}</small>}
        {failed && <p role="alert">{t("This service is temporarily unavailable. Please try again later.")}</p>}
        {saved && <>
          <strong><Time value={saved.at} /> · {languages[saved.language]}</strong>
          <code>{saved.version}</code>
          <p dir="auto" lang={saved.language} style={{ whiteSpace: "pre-wrap" }}>{saved.body}</p>
        </>}
        <div className="security-actions">
          {saved?.previous && <button type="button" className="secondary" disabled={busy}
            onClick={() => load(saved.previous)}>{label("previous")}</button>}
          {(failed || (saved && saved.version !== latest.version)) &&
            <button type="button" className="secondary" disabled={busy} onClick={() => load(latest.version)}>{label("latest")}</button>}
        </div>
      </section>
    </details>
  );
}
