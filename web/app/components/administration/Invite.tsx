import { useState } from "react";
import { invite, useAccessTask } from "~/lib/client/usecase/access";
import { accessText } from "~/lib/client/usecase/accessText";
import { Notice } from "../shared/Notice";
import { useLanguage } from "~/lib/client/usecase/localization";

export function Invite() {
  const { language, t } = useLanguage();
  const labels = accessText[language];
  const [sent, setSent] = useState(false);
  const [open, setOpen] = useState(false);
  const { busy, failed, pending, run } = useAccessTask();
  return <details onToggle={event => setOpen(event.currentTarget.open)}>
    <summary>{labels.invite}</summary>
    {open && <form method="post" className="stack" onSubmit={event => {
      event.preventDefault();
      const form = event.currentTarget;
      const email = String(new FormData(form).get("recipient")).trim();
      setSent(false);
      void run(async signal => {
        await invite(signal, email);
        form.reset();
        setSent(true);
      });
    }}>
      <label>{t("Email address")}<input type="email" required name="recipient" autoComplete="off" readOnly={busy} /></label>
      <button disabled={busy}>{labels.send}</button>
      {sent && <p role="status">{labels.sent}</p>}
      <Notice feedback={{ pending }} />
      {failed && <p role="alert">{labels.error}</p>}
    </form>}
  </details>;
}
