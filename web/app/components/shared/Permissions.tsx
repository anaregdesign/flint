import { useLanguage, type Message } from "~/lib/client/usecase/localization";
import { Check } from "lucide-react";

const labels: Record<string, Message> = {
  email: "Email address",
  email_verified: "Email verification status",
  nickname: "Nickname",
  picture: "Profile picture URL",
  locale: "Language preference",
  zoneinfo: "Time zone",
};

export function Permissions({ claims, choose }: { claims: string[]; choose?: "allow" | "withdraw" }) {
  const { t } = useLanguage();
  return (
    <ul className="permissions">
      {claims.map((claim) => (
        <li key={claim}>
          {choose ? <label className="security-heading">
            <input type="checkbox" name="claim" value={claim} defaultChecked={choose === "allow"} />
            {choose === "allow" && <input type="hidden" name="requested" value={claim} />}
            <span>{Object.hasOwn(labels, claim) ? t(labels[claim]) : claim}</span>
          </label> : <>
            <Check size={18} aria-hidden />
            <span>{Object.hasOwn(labels, claim) ? t(labels[claim]) : claim}</span>
          </>}
          <code>{claim}</code>
        </li>
      ))}
    </ul>
  );
}
