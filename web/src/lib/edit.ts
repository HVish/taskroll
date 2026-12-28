import { useState } from "react";
import { ApiError, api, type Edit, type Row } from "./api";

interface Values {
  epic: string;
  title: string;
  description: string;
  intro: string; // an epic's description
  size: string;
  component: string;
  assignee: string; // a person's handle
  labels: string[];
  depends: string[];
}

export function valueOf<K extends keyof Values>(row: Row, key: K): Values[K] {
  if (key === "assignee") return (row.assignee?.id ?? "") as Values[K];
  const empty = key === "labels" || key === "depends" ? [] : "";
  return (row[key] ?? empty) as Values[K];
}

// useField saves one value of an item. When somebody changed it first the
// server refuses: the row then shows the newer value, and mine keeps what
// this person chose or typed until they save it over that or let it go.
export function useField<K extends keyof Values>(row: Row, key: K, onRow: (row: Row, saved: boolean) => void) {
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [mine, setMine] = useState<Values[K] | null>(null);

  const clear = () => {
    setError("");
    setMine(null);
  };
  const save = async (to: Values[K], from: Values[K] = valueOf(row, key)): Promise<"saved" | "stale" | "failed"> => {
    setBusy(true);
    clear();
    try {
      onRow(await api.edit(row.id, { [key]: { from, to } } as Edit), true);
      return "saved";
    } catch (e) {
      setError((e as Error).message);
      if (e instanceof ApiError && e.item) {
        setMine(to);
        onRow(e.item, false);
        return "stale";
      }
      return "failed";
    } finally {
      setBusy(false);
    }
  };
  return { busy, error, mine, save, clear };
}
