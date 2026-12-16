function firstLanguage(values: readonly string[]) {
  for (const value of values) {
    if (typeof value !== "string" || !value || value.length > 64) continue;
    try {
      const [tag] = Intl.getCanonicalLocales(value);
      if (tag && tag.length <= 64) return tag;
    } catch { /* Try the next preference. */ }
  }
}

// Read these independently. Neither depends on the display-language cookie,
// and neither is required for registration.
export function initialProfile() {
  let locale, zoneinfo;
  try { locale = firstLanguage(navigator.languages); } catch { /* Unavailable. */ }
  if (!locale) {
    try { locale = firstLanguage([navigator.language]); } catch { /* Unavailable. */ }
  }
  try {
    const zone = new Intl.DateTimeFormat().resolvedOptions().timeZone;
    if (zone && zone.length <= 128 && !/^[+-]/.test(zone)) zoneinfo = zone;
  } catch { /* Unavailable. */ }
  return locale || zoneinfo ? { locale, zoneinfo } : undefined;
}
