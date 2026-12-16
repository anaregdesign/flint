import { useLanguage } from "~/lib/client/usecase/localization";

export function Time({ value }: { value?: string }) {
  const { language } = useLanguage();
  if (!value || !Number.isFinite(Date.parse(value))) return <>—</>;
  return <time dateTime={value} title={value}>{new Date(value).toLocaleString(language, {
    dateStyle: "medium", timeStyle: "medium",
  })}</time>;
}
