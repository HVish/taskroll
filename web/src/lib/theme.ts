import { readPref, writePref } from "./prefs";

export const THEMES = ["light", "dark", "system"] as const;
export type Theme = (typeof THEMES)[number];

const system = window.matchMedia("(prefers-color-scheme: dark)");

export const storedTheme = (): Theme => THEMES.find((t) => t === readPref("theme")) ?? "system";

export function applyTheme(theme: Theme = storedTheme()) {
  document.documentElement.classList.toggle("dark", theme === "dark" || (theme === "system" && system.matches));
}

export function setTheme(theme: Theme) {
  writePref("theme", theme);
  applyTheme(theme);
}

system.addEventListener("change", () => applyTheme());
