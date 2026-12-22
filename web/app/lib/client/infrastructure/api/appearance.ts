import { api, RequestError, text } from "./http";

export const defaultTheme = "mono";
export const themes = [defaultTheme, "night", "dawn", "harbor", "sakura"] as const;
export type Theme = typeof themes[number];
export type Appearance = { displayName: string; theme: Theme; version: string };

export function themeValue(raw: unknown) {
  const theme = themes.find(value => value === raw);
  if (!theme) throw new RequestError(400);
  return theme;
}

function parse(data: Record<string, unknown>): Appearance {
  return { displayName: text(data.display_name), theme: themeValue(data.theme), version: text(data.version) };
}

export async function readAppearance(signal: AbortSignal) {
  return parse(await api("appearance", signal));
}

export async function updateAppearance(signal: AbortSignal, setting: Appearance, proof: string) {
  const { displayName, theme, version } = setting;
  return parse(await api("admin/appearance", signal, { display_name: displayName, theme, version, proof }));
}
