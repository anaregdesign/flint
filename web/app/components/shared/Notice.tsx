import { CircleAlert, CircleCheck } from "lucide-react";
import type { Feedback } from "~/lib/client/usecase/feedback";

export function Notice({ feedback }: { feedback?: Feedback }) {
  const { error, message } = feedback ?? {};
  if (!error && !message) return null;
  const Icon = error ? CircleAlert : CircleCheck;
  return (
    <p className={error ? "notice warning" : "notice"} role={error ? "alert" : "status"}>
      <Icon size={19} aria-hidden />
      {error || message}
    </p>
  );
}
