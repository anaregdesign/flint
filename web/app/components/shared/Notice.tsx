import { useLanguage } from "~/lib/client/usecase/localization";
import { CircleAlert, CircleCheck, Clock } from "lucide-react";
import type { Feedback } from "~/lib/client/usecase/feedback";

export function Notice({ feedback }: { feedback?: Feedback }) {
  const { t } = useLanguage();
  if (feedback?.pending) return (
    <p className="notice pending" role="status">
      <Clock size={19} aria-hidden />
      {t("Request accepted. Please don’t submit it again. Check the result later.")}
    </p>
  );
  const { error, message } = feedback ?? {};
  const content = error ?? message;
  if (!content) return null;
  const Icon = error ? CircleAlert : CircleCheck;
  return (
    <p className={error ? "notice warning" : "notice"} role={error ? "alert" : "status"}>
      <Icon size={19} aria-hidden />
      {t(content)}
    </p>
  );
}
