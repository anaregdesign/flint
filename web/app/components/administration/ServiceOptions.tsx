import type { Client } from "~/lib/client/infrastructure/api/clients";
import { platformText } from "~/lib/client/usecase/platformText";
import { useLanguage } from "~/lib/client/usecase/localization";

export function ServiceOptions({ client }: { client?: Client }) {
  const { language } = useLanguage();
  const label = platformText(language);
  return <details>
    <summary>{label("options")}</summary>
    <div className="stack">
      {(["management", "support", "events", "logout"] as const).map(name =>
        <label key={name}>{label(name)}
          <input type="url" name={name} pattern="https://.+" defaultValue={client?.[name]} />
        </label>)}
      <label>{label("redirects")}<textarea name="after" defaultValue={client?.after.join("\n")} /></label>
      <label>{label("resource")}<input name="resource" defaultValue={client?.resource} /></label>
      <div className="admin-checks">
        <label><input name="refresh" type="checkbox" defaultChecked={client?.refresh} />{label("refresh")}</label>
        <label><input name="recovery" type="checkbox" defaultChecked={client?.recovery} />{label("recovery")}</label>
      </div>
    </div>
  </details>;
}
