import { Check } from "lucide-react";

const labels: Record<string, string> = {
  email: "Email address",
  email_verified: "Email verification status",
  nickname: "Nickname",
  preferred_username: "Suggested username",
  picture: "Profile picture URL",
  locale: "Language preference",
  zoneinfo: "Time zone",
};

export function Permissions({ claims }: { claims: string[] }) {
  return (
    <ul className="permissions">
      {claims.map((claim) => (
        <li key={claim}>
          <Check size={18} aria-hidden />
          <span>{Object.hasOwn(labels, claim) ? labels[claim] : claim}</span>
          <code>{claim}</code>
        </li>
      ))}
    </ul>
  );
}
