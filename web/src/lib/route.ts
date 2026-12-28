import { useCallback, useEffect, useRef, useState } from "react";
import { ALL, type Filters } from "./api";

// Every address the app has is read and written here. The board, the list
// and the epics have one each, under their project's on a shared server; the filters and the item open in the panel
// are in the query, so a view can be linked to and survives a reload and
// Back. The server knows the same paths (isPage in internal/web/server.go)
// and query names (viewQuery in hosted.go).

export type View = "board" | "list" | "epics" | "item";

export interface Route {
  view: View;
  project: string; // a key, ALL, or "" where the address names none
  item: string | null; // in the panel, or the page itself when view is "item"
  filters: Filters;
}

export const NO_FILTERS: Filters = { status: "", epic: "", type: "", label: "", component: "", size: "", text: "", ready: false, blocked: false, all: false };

const VIEW_PATHS = { board: "/", list: "/list", epics: "/epics" } as const;
const PROJECT = /^\/projects\/([^/]+)(\/list|\/epics)?\/?$/;
const ITEM = /^\/items\/([^/]+)\/?$/;
const TEXT_FILTERS = ["status", "epic", "type", "label", "component", "size", "text"] as const;
const FLAG_FILTERS = ["ready", "blocked", "all"] as const;

export const APPROVE_PATH = "/approve";
export const SIGNED_OUT_PATH = "/signed-out";
export const itemPath = (id: string) => "/items/" + encodeURIComponent(id);

export function parseRoute(path: string, search: string): Route {
  const m = ITEM.exec(path);
  if (m) {
    try {
      return { view: "item", project: "", item: decodeURIComponent(m[1]), filters: NO_FILTERS };
    } catch {
      return { view: "item", project: "", item: m[1], filters: NO_FILTERS };
    }
  }
  const q = new URLSearchParams(search);
  const filters: Filters = { ...NO_FILTERS };
  for (const k of TEXT_FILTERS) (filters as unknown as Record<string, string>)[k] = q.get(k) ?? "";
  for (const k of FLAG_FILTERS) filters[k] = q.get(k) === "1";
  const p = PROJECT.exec(path);
  const at = p ? (p[2] ?? "/") : path;
  const view = at === VIEW_PATHS.list ? "list" : at === VIEW_PATHS.epics ? "epics" : "board";
  return { view, project: p?.[1] ?? "", item: q.get("item"), filters };
}

export function hrefOf({ view, project, item, filters }: Route): string {
  if (view === "item") return itemPath(item ?? "");
  const q = new URLSearchParams();
  for (const k of TEXT_FILTERS) if (filters[k]) q.set(k, filters[k]);
  for (const k of FLAG_FILTERS) if (filters[k]) q.set(k, "1");
  if (item) q.set("item", item);
  const query = q.toString();
  const path = !project ? VIEW_PATHS[view] : `/projects/${project}` + (view === "board" ? "" : VIEW_PATHS[view]);
  return path + (query && "?" + query);
}

// boardOf is a project's board, or the tracker's own.
export const boardOf = (project: string): Route => ({ view: "board", project, item: null, filters: NO_FILTERS });
export const isAll = (project: string) => project === ALL;

const here = () => parseRoute(window.location.pathname, window.location.search);

export type Go = (next: Partial<Route>, replace?: boolean) => void;

export function useRoute(): [Route, Go] {
  const [route, setRoute] = useState<Route>(here);
  const latest = useRef(route);
  const show = useCallback((r: Route) => {
    latest.current = r;
    setRoute(r);
  }, []);
  useEffect(() => {
    const onPop = () => show(here());
    window.addEventListener("popstate", onPop);
    return () => window.removeEventListener("popstate", onPop);
  }, [show]);
  const go = useCallback<Go>(
    (change, replace = false) => {
      const next = { ...latest.current, ...change };
      const href = hrefOf(next);
      if (href !== window.location.pathname + window.location.search) {
        window.history[replace ? "replaceState" : "pushState"](null, "", href);
      }
      show(next);
    },
    [show],
  );
  return [route, go];
}

// openFrom opens an item where it was asked for: a new tab with the key a
// link has for it, or this page.
export const openFrom = (e: { metaKey: boolean; ctrlKey: boolean }, id: string, onOpen: (id: string) => void) => {
  if (e.metaKey || e.ctrlKey) window.open(itemPath(id), "_blank", "noopener");
  else onOpen(id);
};
