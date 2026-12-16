import type { ReactNode } from "react";
import { useLanguage, type Message } from "~/lib/client/usecase/localization";

// Keep the dynamic detail as a React node so translations can move the
// placeholder while preserving emphasis, bidirectional isolation and escaping.
export function LocalizedDetail({ message, children }: {
  message: Extract<Message, `${string}{value}${string}`>;
  children: ReactNode;
}) {
  const { t } = useLanguage();
  const [before, after] = t(message).split("{value}");
  return <>{before}{children}{after}</>;
}
