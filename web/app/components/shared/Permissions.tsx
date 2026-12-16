import { useLanguage, type Message } from "~/lib/client/usecase/localization";
import { Check } from "lucide-react";

const labels: Record<string, Message> = {
  email: "Email address",
  email_verified: "Email verification status",
  nickname: "Nickname",
  preferred_username: "Suggested username",
  picture: "Profile picture URL",
  locale: "Language preference",
  zoneinfo: "Time zone",
};

export function Permissions({ claims }: { claims: string[] }) {
  const { t } = useLanguage();
  return (
    <ul className="permissions">
      {claims.map((claim) => (
        <li key={claim}>
          <Check size={18} aria-hidden />
          <span>{Object.hasOwn(labels, claim) ? t(labels[claim]) : claim}</span>
          <code>{claim}</code>
        </li>
      ))}
    </ul>
  );
}
