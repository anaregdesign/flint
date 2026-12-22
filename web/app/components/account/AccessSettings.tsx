import { useEffect, useState } from "react";
import { accessStatus, codes, external, useAccessOptions, useAccessTask } from "~/lib/client/usecase/access";
import { accessText } from "~/lib/client/usecase/accessText";
import { Notice } from "../shared/Notice";
import { useLanguage } from "~/lib/client/usecase/localization";

export function AccessSettings() {
  const { language } = useLanguage();
  const labels = accessText[language];
  const { busy, failed, pending, run } = useAccessTask();
  const { issuer } = useAccessOptions();
  const [status, setStatus] = useState<Awaited<ReturnType<typeof accessStatus>>>();
  const [secrets, setSecrets] = useState<string[]>([]);
  useEffect(() => {
    const controller = new AbortController();
    const clear = () => setSecrets([]);
    window.addEventListener("pagehide", clear);
    void accessStatus(controller.signal).then(setStatus).catch(() => {});
    return () => {
      window.removeEventListener("pagehide", clear);
      controller.abort();
    };
  }, []);
  if (!status) return null;
  function update(revoke: boolean) {
    setSecrets([]);
    void run(async signal => {
      const batch = await codes(signal, revoke);
      setSecrets(batch);
      setStatus(previous => previous && { ...previous, remaining: batch.length });
    });
  }
  return <>
    <section className="stack">
      <h2>{labels.codes}</h2>
      <p>{labels.warning}</p>
      <small>{labels.left} <strong>{status.remaining}</strong></small>
      {secrets.length > 0 ? <>
        <p role="status">{labels.store}</p>
        <div>{secrets.map(value => <div key={value}><code>{value}</code></div>)}</div>
        <button type="button" onClick={() => setSecrets([])}>{labels.done}</button>
      </> : <>
        <button type="button" disabled={busy} onClick={() => update(false)}>{labels.replace}</button>
        {status.remaining > 0 && <button className="secondary" type="button" disabled={busy} onClick={() => update(true)}>{labels.remove}</button>}
      </>}
    </section>
    {(issuer || status.linked) && <section className="stack">
      <h2>{labels.provider}</h2>
      {!status.linked && <strong><bdi>{issuer}</bdi></strong>}
      <p>{status.linked ? labels.ends : labels.about}</p>
      <button type="button" className="secondary" disabled={busy}
        onClick={() => void run(signal => external(signal, status.linked ? "unlink" : "link"))}>
        {status.linked ? labels.unlink : labels.link}
      </button>
    </section>}
    <Notice feedback={{ pending }} />
    {failed && <p role="alert">{labels.error}</p>}
  </>;
}
