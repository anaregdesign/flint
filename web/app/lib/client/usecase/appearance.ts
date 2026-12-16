import { readAppearance, themeValue, updateAppearance } from "../infrastructure/api/appearance";
import { text } from "../infrastructure/api/http";
import { changeFailure } from "./administration";
import { reauthenticate } from "./settings";
import type { Feedback } from "./feedback";

export async function initialAppearance(signal: AbortSignal) {
  try {
    return await readAppearance(signal);
  } catch {
    // A public fallback must never become an editable or persistent default.
    return undefined;
  }
}

export const maxNameLength = 64;

export function normalizeDisplayName(input: string) {
  if (/[\p{Cc}\p{Zl}\p{Zp}\p{Bidi_Control}\uFFFD]/u.test(input)) return "";
  const name = input.replace(/^\p{White_Space}+|\p{White_Space}+$/gu, "");
  const visible = name.replace(/[\p{Default_Ignorable_Code_Point}\u2800]/gu, "");
  if ([...name].length > maxNameLength || !/[\p{L}\p{N}\p{P}\p{S}]/u.test(visible)) return "";
  return name;
}

export async function saveAppearance(request: Request): Promise<Feedback> {
  const data = await request.formData();
  const displayName = normalizeDisplayName(String(data.get("display_name") ?? ""));
  if (!displayName) return { error: "Enter a visible name of up to 64 characters." };
  try {
    const version = text(data.get("version"));
    const theme = themeValue(data.get("theme"));
    const proof = await reauthenticate(request.signal);
    await updateAppearance(request.signal, { displayName, theme, version }, proof);
    return { message: "Appearance saved." };
  } catch (error) {
    return changeFailure(error);
  }
}
