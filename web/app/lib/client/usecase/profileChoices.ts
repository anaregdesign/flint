import type { Language } from "../infrastructure/browser/language";

// Profile preferences are independent of the UI translations. Offer the
// two-letter languages, plus common regional and writing-system preferences.
const tags = `
  aa ab ae af ak am an ar as av ay az ba be bg bh bi bm bn bo br bs ca ce ch co cr cs cu cv cy
  da de dv dz ee el en eo es et eu fa ff fi fj fo fr fy ga gd gl gn gu gv ha he hi ho hr ht hu hy hz
  ia id ie ig ii ik io is it iu ja jv ka kg ki kj kk kl km kn ko kr ks ku kv kw ky
  la lb lg li ln lo lt lu lv mg mh mi mk ml mn mr ms mt my na nb nd ne ng nl nn no nr nv ny
  oc oj om or os pa pi pl ps pt qu rm rn ro ru rw sa sc sd se sg si sk sl sm sn so sq sr ss st su sv sw
  ta te tg th ti tk tl tn to tr ts tt tw ty ug uk ur uz ve vi vo wa wo xh yi yo za zh zu
  ar-EG ar-SA bn-BD cs-CZ da-DK de-AT de-CH de-DE el-GR en-AU en-CA en-GB en-IN en-NZ en-US
  es-419 es-AR es-ES es-MX es-US fa-IR fi-FI fil fr-BE fr-CA fr-CH fr-FR he-IL hi-IN hu-HU id-ID
  it-IT ja-JP ko-KR ms-MY nb-NO nl-BE nl-NL pl-PL pt-BR pt-PT ro-RO ru-RU sr-Cyrl sr-Latn sv-SE
  th-TH tr-TR uk-UA ur-PK vi-VN yue zh-CN zh-Hans zh-Hant zh-HK zh-TW
`.trim().split(/\s+/);

export type ProfileField = "locale" | "zoneinfo";
export type Choice = { value: string; label: string; search: string };

export function searchKey(text: string) {
  return text.normalize("NFKD").toLowerCase().replace(/[\u0300-\u036f]/g, "")
    .replace(/[_/]/g, " ").replace(/gmt/g, "utc").replace(/([+-])0(?=\d(?:$|:))/g, "$1").trim();
}

function languages(language: Language, current: string): Choice[] {
  const names = new Intl.DisplayNames(language, { type: "language" });
  const english = new Intl.DisplayNames("en", { type: "language" });
  const order = new Intl.Collator(language);
  // Collapse spelling variants for display, retaining the exact saved string
  // so that editing another field cannot normalize an existing claim.
  const distinct = new Map(tags.map(tag => [tag.toLowerCase(), tag]));
  if (current) distinct.set(current.toLowerCase(), current);
  return [...distinct.values()].map(value => {
    let label = value, aliases = "";
    try {
      label = names.of(value) ?? value;
      const native = new Intl.DisplayNames(value, { type: "language" });
      aliases = [native.of(value), english.of(value)].join(" ");
    } catch { /* Preserve an existing tag even if this browser cannot name it. */ }
    return { value, label, search: searchKey([label, value, aliases].join(" ")) };
  }).sort((a, b) => order.compare(a.label, b.label));
}

export function matchingChoices(choices: Choice[], field: ProfileField, query: string, details: boolean) {
  const baseOnly = field === "locale" && !details && !query.includes("-");
  return choices.filter(choice => (!baseOnly || !choice.value.includes("-")) && choice.search.includes(query));
}

// Some ICU versions still return the historical zone names.
const renamed: Record<string, string> = {
  "Asia/Calcutta": "Asia/Kolkata", "Asia/Katmandu": "Asia/Kathmandu",
  "Europe/Kiev": "Europe/Kyiv", "Asia/Rangoon": "Asia/Yangon",
};

function timeZones(current: string): Choice[] {
  const now = new Date();
  const zones = Intl.supportedValuesOf("timeZone");
  const choices = new Map<string, Choice>();
  for (const zone of ["UTC", ...zones, current]) {
    if (!zone) continue;
    const value = zone === current ? zone : renamed[zone] ?? zone;
    let label = "";
    try {
      const offset = new Intl.DateTimeFormat("en", { timeZone: zone, timeZoneName: "longOffset" })
        .formatToParts(now).find(part => part.type === "timeZoneName")?.value;
      label = offset === "GMT" ? "UTC+00:00" : (offset ?? "").replace("GMT", "UTC");
    } catch {
      if (zone !== current) continue;
    }
    const aliases = value === "Asia/Tokyo" ? "東京 日本" : "";
    const search = searchKey([value, zone, aliases, label, label.replace("UTC", "")].join(" "));
    choices.set(value, { value, label, search });
  }
  return [...choices.values()];
}

export function profileChoices(field: ProfileField, language: Language, current: string): Choice[] {
  return field === "locale" ? languages(language, current) : timeZones(current);
}
