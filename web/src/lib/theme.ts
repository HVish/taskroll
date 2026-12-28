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

// The colours a viewer can pick; index.css has what each one is.
export const COLORS = ["blue", "violet", "rose", "orange", "green", "teal", "grey"] as const;
export type Color = (typeof COLORS)[number];

export const storedColor = (): Color => COLORS.find((c) => c === readPref("color")) ?? "blue";

export function applyColor(color: Color = storedColor()) {
  document.documentElement.dataset.color = color;
}

export function setColor(color: Color) {
  writePref("color", color);
  applyColor(color);
}

system.addEventListener("change", () => applyTheme());
