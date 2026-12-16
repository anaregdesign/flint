import { useState } from "react";
import { useLanguage } from "~/lib/client/usecase/localization";
import { profileText } from "~/lib/client/usecase/profileText";

const palettes = [
  ["#172f42", "#f6d365", "#ff8e6e", "#8ae3cb"],
  ["#332b5e", "#f8bdce", "#c6a0ff", "#f6dd84"],
  ["#163d3e", "#a6e4ac", "#ffb36f", "#6fd3c6"],
  ["#492c41", "#f48987", "#ffd9a3", "#ddb4f5"],
  ["#e3f4f9", "#175888", "#159991", "#ed724c"],
  ["#fff1cb", "#844868", "#dd633f", "#5c6cb2"],
  ["#edebff", "#713d85", "#ca5382", "#327aa5"],
  ["#dff8e5", "#006968", "#599346", "#d35c38"],
];

const shapes = [
  "M-5-5H5A10 10 0 0 1-5 5Z",
  "M-5 5V-5L5 5Z",
  "M-5 0a5 5 0 1 0 10 0a5 5 0 1 0-10 0",
  "M-5 5Q-5-5 5-5Q5 5-5 5",
];

// Every path, transform and color comes from fixed geometry and a small
// palette. Neither account references nor the seed appear in the SVG.
function Avatar({ seed, label }: { seed: string; label: string }) {
  const digits = Array.from(seed, digit => parseInt(digit, 16));
  const colors = palettes[digits[0] % palettes.length];
  return <svg viewBox="0 0 36 36" role="img" aria-label={label}>
    <rect width="36" height="36" fill={colors[0]} />
    {digits.slice(1, 10).map((d, i) => {
      const x = 8 + (i % 3) * 10;
      const y = 8 + Math.floor(i / 3) * 10;
      const color = (digits[10 + (i % 6)] + i) % 3 + 1;
      return <path key={i} d={shapes[d % 4]} fill={colors[color]}
        transform={`translate(${x} ${y}) rotate(${Math.floor(d / 4) * 90})`} />;
    })}
  </svg>;
}

function validPicture(value: string) {
  if (!/^https:\/\//i.test(value) || value.includes("\\") || new TextEncoder().encode(value).length > 2048) return false;
  try {
    const url = new URL(value);
    return !url.username && !url.password && !/^https:\/\/[^/?#]*@/i.test(value);
  } catch {
    return false;
  }
}

export function ProfilePicture({ seed, initial = "" }: { seed: string; initial?: string }) {
  const { language, t } = useLanguage();
  const text = profileText[language];
  const [value, setValue] = useState(initial);
  const [preview, setPreview] = useState<"idle" | "loading" | "loaded" | "failed">("idle");
  const url = value.trim();
  const invalid = !!url && !validPicture(url);
  return <div className="profile-picture">
    <div className="profile-avatar">
      {preview !== "loaded" && <Avatar seed={seed} label={text.defaultPicture} />}
      {(preview === "loading" || preview === "loaded") &&
        <img key={url} referrerPolicy="no-referrer" src={url} alt={text.previewPicture}
          hidden={preview === "loading"} onLoad={() => setPreview("loaded")} onError={() => setPreview("failed")} />}
    </div>
    <label>{t("Picture URL")}
      <input name="picture" type="url" value={value} aria-invalid={invalid} aria-describedby="picture-detail"
        placeholder="https://example.com/photo.jpg" ref={input => { input?.setCustomValidity(invalid ? text.invalidPicture : ""); }}
        onChange={event => {
          setPreview("idle");
          setValue(event.currentTarget.value);
        }} />
    </label>
    <small id="picture-detail" aria-live="polite">
      {invalid ? text.invalidPicture : preview === "failed" ? text.failedPicture :
        url ? text.previewHint : t("{service} stores only the HTTPS address.")}
    </small>
    {url && !invalid && preview !== "loaded" &&
      <button type="button" className="secondary" disabled={preview === "loading"}
        onClick={() => setPreview("loading")}>{preview === "loading" ? text.loading : text.preview}</button>}
  </div>;
}
