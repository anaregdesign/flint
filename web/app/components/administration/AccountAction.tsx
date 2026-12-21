import type { Change } from "~/lib/client/infrastructure/api/administration";
import { useLanguage, type Message } from "~/lib/client/usecase/localization";
import { ConfirmAction } from "../shared/ConfirmAction";

const actions = {
  promote: ["Promote to administrator", "Verify this person’s identity and entitlement independently first. They will gain full administrative access and must sign in again."],
  demote: ["Remove administrator role", "This person will lose administrative access and must sign in again."],
  suspend: ["Suspend account", "This stops sign-in and invalidates current {service} sessions and UserInfo tokens."],
  reinstate: ["Reinstate account", "This person can sign in again. Previous sessions and tokens stay invalid."],
  delete: ["Delete account", "This permanently deletes the account. A new account with the same email will have a different identity."],
  "revoke-all": ["Revoke all access", "Invalidate all {service} sessions, pending codes, UserInfo tokens and recovery grants. App sessions and issued ID tokens have separate lifetimes."],
  "revoke-session": ["End session", "End this session only. Other sessions and issued tokens keep their original lifetimes."],
  "remove-key": ["Remove passkey", "Remove this passkey and invalidate previous sessions and UserInfo tokens."],
  "cancel-recovery": ["Cancel recovery", "Invalidate pending recovery links, grants and enrollment attempts."],
  withdraw: ["Withdraw access", "Stop sharing approved details with this client. The shared account ID stays the same."],
} satisfies Record<Exclude<Change, "retry-mail">, [Message, Message]>;

type Props = { action: keyof typeof actions; target: string; id?: string };

export function AccountAction({ action, target, id }: Props) {
  const { t } = useLanguage();
  const [label, explanation] = actions[action];
  return <ConfirmAction action={action} label={label} explanation={explanation} danger={action === "delete"}
    target={id ? target + " · " + id : target} fields={id ? { id } : undefined}>
    {(action === "delete" || action === "suspend") &&
      <p>{t("This also disables every application this account registered as a developer. Reinstating the account does not re-enable them.")}</p>}
    {action === "delete" && <p>{t("Verify the requester, review exports and ownership transfers with every app, and track outstanding work in the restricted case.")}</p>}
  </ConfirmAction>;
}
