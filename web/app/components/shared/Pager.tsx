import { Form } from "react-router";
import { ArrowRight } from "lucide-react";
import { Submit } from "~/components/shared/Submit";
import { useLanguage } from "~/lib/client/usecase/localization";

type Props = { cursor?: string; first: boolean; filters?: Record<string, string | undefined> };

// Post continuations with the original filters. Email addresses and cursors stay out of the URL.
export function Pager({ cursor, first, filters }: Props) {
  const { t } = useLanguage();
  if (!cursor && first) return null;
  return (
    <Form method="post" className="admin-actions pager">
      {Object.entries(filters ?? {}).map(([key, value]) =>
        value && <input key={key} type="hidden" name={key} value={value} />)}
      {!first && <Submit className="plain" name="cursor" value="" pending="Loading…">{t("First page")}</Submit>}
      {cursor && <Submit className="secondary" name="cursor" value={cursor} pending="Loading…">
        {t("Next page")} <ArrowRight size={16} />
      </Submit>}
    </Form>
  );
}
