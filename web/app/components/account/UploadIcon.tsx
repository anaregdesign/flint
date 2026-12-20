import { useState } from "react";
import { useRevalidator } from "react-router";
import { api } from "~/lib/client/infrastructure/api/http";
import { useLanguage } from "~/lib/client/usecase/localization";
import { platformText } from "~/lib/client/usecase/platformText";

async function thumbnail(file: File) {
  if (!["image/png", "image/jpeg"].includes(file.type) || file.size > 8 * 1024 * 1024) throw Error();
  const source = await createImageBitmap(file);
  try {
    const canvas = document.createElement("canvas");
    canvas.width = canvas.height = 160;
    const side = Math.min(source.width, source.height);
    canvas.getContext("2d")!.drawImage(source, (source.width - side) / 2, (source.height - side) / 2,
      side, side, 0, 0, 160, 160);
    return canvas.toDataURL("image/png").split(",")[1];
  } finally {
    source.close();
  }
}

export function UploadIcon({ present }: { present: boolean }) {
  const { language } = useLanguage();
  const label = platformText(language);
  const revalidator = useRevalidator();
  const [status, setStatus] = useState("idle");
  const [version, setVersion] = useState(0);
  async function change(file?: File) {
    setStatus("saving");
    try {
      await api("avatar", new AbortController().signal, file ? { image: await thumbnail(file) } : { remove: true });
      setVersion(n => n + 1);
      await revalidator.revalidate();
      setStatus("idle");
    } catch { setStatus("failed"); }
  }
  return <section className="stack">
    {present && <img src={"/api/avatar?v=" + version} alt={label("upload")} width="80" height="80" />}
    <label>{label("upload")}
      <input type="file" accept="image/jpeg,image/png" disabled={status === "saving"} onChange={event => {
        const file = event.target.files?.[0];
        event.target.value = "";
        if (file) void change(file);
      }} />
    </label>
    <small>{label("imageHelp")}</small>
    {present && <button disabled={status === "saving"} type="button" className="secondary"
      onClick={() => void change()}>{label("remove")}</button>}
    {status === "failed" && <p role="alert">{label("failed")}</p>}
  </section>;
}
