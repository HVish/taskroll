import { useCallback, useState } from "react";

// How a viewer likes the page: widths, the theme, how items open. It stays
// in the browser, whose storage can be missing or throw; then a choice lasts
// for the visit only.
export function readPref(key: string): string | null {
  try {
    return localStorage.getItem("taskroll." + key);
  } catch {
    return null;
  }
}

export function writePref(key: string, value: string) {
  try {
    localStorage.setItem("taskroll." + key, value);
  } catch {
    /* see above */
  }
}

export function useChoice<T extends string>(key: string, choices: readonly T[], fallback: T): [T, (v: T) => void] {
  const [value, setValue] = useState<T>(() => {
    const had = readPref(key);
    return choices.find((c) => c === had) ?? fallback;
  });
  const set = useCallback(
    (v: T) => {
      setValue(v);
      writePref(key, v);
    },
    [key],
  );
  return [value, set];
}

export interface Width {
  px: number;
  min: number;
  max: number;
  set: (px: number) => void;
  reset: () => void;
}

export function useWidth(key: string, normal: number, min: number, max: number): Width {
  const fit = (n: number) => Math.round(Math.min(max, Math.max(min, n)));
  const [px, setPx] = useState(() => {
    const had = Number(readPref(key));
    return had > 0 ? fit(had) : normal;
  });
  const set = (n: number) => {
    setPx(fit(n));
    writePref(key, String(fit(n)));
  };
  return { px, min, max, set, reset: () => set(normal) };
}
