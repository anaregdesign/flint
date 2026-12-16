import { LoaderCircle } from "lucide-react";
import { useNavigation } from "react-router";
import type { ComponentProps } from "react";

type Props = ComponentProps<"button"> & { pending?: string };

export function Submit({ pending = "Working…", children, ...props }: Props) {
  const navigation = useNavigation();
  const busy = navigation.state !== "idle";
  const active = busy && navigation.formData &&
    (!props.name || navigation.formData.get(props.name) === props.value);
  return (
    <button {...props} type="submit" disabled={busy || props.disabled} aria-busy={!!active}>
      {active ? <><LoaderCircle size={20} className="spin" aria-hidden />{pending}</> : children}
    </button>
  );
}
