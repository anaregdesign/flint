import { useLanguage, type Message } from "~/lib/client/usecase/localization";
import { LoaderCircle } from "lucide-react";
import { useNavigation } from "react-router";
import type { ComponentProps } from "react";

type Props = ComponentProps<"button"> & { pending?: Message; intent?: string };

export function Submit({ pending = "Working…", intent, children, ...props }: Props) {
  const { t } = useLanguage();
  const navigation = useNavigation();
  const busy = navigation.state !== "idle";
  const active = busy && navigation.formData &&
    (!intent || navigation.formData.get("action") === intent) &&
    (!props.name || navigation.formData.get(props.name) === props.value);
  return (
    <button {...props} type="submit" disabled={busy || props.disabled} aria-busy={!!active}>
      {active ? <><LoaderCircle size={20} className="spin" aria-hidden />{t(pending)}</> : children}
    </button>
  );
}
