import { useEffect, useMemo, useState } from "react";
import { ALL, api, type Epic, type Row } from "./api";

const MOST = 50;

// findItems matches every word against ids and titles, an id that starts
// with the text first.
export function findItems(rows: Row[], text: string): Row[] {
  const typed = text.trim().toLowerCase();
  const words = typed.split(/\s+/);
  const found = rows.filter((r) => {
    const hay = `${r.id} ${r.title} ${r.former?.join(" ") ?? ""}`.toLowerCase();
    return words.every((w) => hay.includes(w));
  });
  const rank = (r: Row) => (typed && r.id.toLowerCase().startsWith(typed) ? 0 : 1);
  return found.sort((a, b) => rank(a) - rank(b)).slice(0, MOST);
}

const asRow = (e: Epic): Row => ({ id: e.id, type: "epic", status: "todo", title: e.title, epic: "", project: e.project, ready: false });

// useSearchItems is every item, and the epics first.
export function useSearchItems(open: boolean, onError: (msg: string) => void): Row[] | null {
  const items = useAllItems(open, onError);
  const [epics, setEpics] = useState<Epic[]>([]);
  useEffect(() => {
    if (!open) return;
    let live = true;
    api
      .epics(ALL)
      .then((e) => live && setEpics(e))
      .catch((e: Error) => live && onError(e.message));
    return () => {
      live = false;
    };
  }, [open, onError]);
  return useMemo(() => items && [...epics.map(asRow), ...items], [items, epics]);
}

// useAllItems loads every item, done ones too, each time a picker opens.
export function useAllItems(open: boolean, onError: (msg: string) => void): Row[] | null {
  const [rows, setRows] = useState<Row[] | null>(null);
  useEffect(() => {
    if (!open) return;
    let live = true;
    api
      .all()
      .then((r) => live && setRows(r))
      .catch((e: Error) => live && onError(e.message));
    return () => {
      live = false;
    };
  }, [open, onError]);
  return rows;
}
