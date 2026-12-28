import { useCallback, useEffect, useRef, useState, type MouseEvent } from "react";
import { ALL, type Filters } from "./api";

// Every address the app has is read and written here. The board, the list,
// the epics and the trash have one each, under their project's on a shared server; the filters and the item open in
// the panel are in the query, so a view can be linked to and survives a reload and
// Back. The server knows the same paths (isPage in internal/web/server.go)
// and query names (viewQuery in hosted.go).

export type View = "board" | "list" | "epics" | "trash" | "item";

export interface Route {
  view: View;
  project: string; // a key, ALL, or "" where the address names none
  item: string | null; // in the panel, or the page itself when view is "item"
  filters: Filters;
}

export const NO_FILTERS: Filters = { status: "", epic: "", type: "", label: "", component: "", assignee: "", size: "", text: "", ready: false, blocked: false, all: false };

const VIEW_PATHS = { board: "/", list: "/list", epics: "/epics", trash: "/trash" } as const;
const PROJECT = /^\/projects\/([^/]+)(\/list|\/epics|\/trash)?\/?$/;
const ITEM = /^\/items\/([^/]+)\/?$/;
const TEXT_FILTERS = ["status", "epic", "type", "label", "component", "assignee", "size", "text"] as const;
const FLAG_FILTERS = ["ready", "blocked", "all"] as const;

export const APPROVE_PATH = "/approve";
export const SIGNED_OUT_PATH = "/signed-out";
export const itemPath = (id: string) => "/items/" + encodeURIComponent(id);

// A key is typed in any case, like an id.
const projectIn = (key: string) => (key.toLowerCase() === ALL ? ALL : key.toUpperCase());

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
  const view = (["list", "epics", "trash"] as const).find((v) => at === VIEW_PATHS[v]) ?? "board";
  return { view, project: projectIn(p?.[1] ?? ""), item: q.get("item"), filters };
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
export const trashOf = (project: string): Route => ({ ...boardOf(project), view: "trash" });
// epicBoard is that board with the items of one epic only, done ones too.
export const epicBoard = (project: string, epic: string): Route => ({ ...boardOf(project), filters: { ...NO_FILTERS, epic, all: true } });
export const isAll = (project: string) => project === ALL;

const here = () => parseRoute(window.location.pathname, window.location.search);

export type Go = (next: Partial<Route>, replace?: boolean) => void;

// Each entry of the history that is ours holds its place in it, so that a step
// Back that must not happen can be taken back, whichever way it went.
const placeOf = (state: unknown): number | null => (state as { at?: number } | null)?.at ?? null;

// stay is asked before Back or Forward shows another page.
export function useRoute(stay: (next: Route) => boolean): [Route, Go] {
  const [route, setRoute] = useState<Route>(here);
  const latest = useRef(route);
  const at = useRef(placeOf(window.history.state) ?? 0);
  const asked = useRef(stay);
  asked.current = stay;
  const show = useCallback((r: Route) => {
    latest.current = r;
    setRoute(r);
  }, []);
  useEffect(() => {
    window.history.replaceState({ at: at.current }, "");
    let returning = false;
    const onPop = (e: PopStateEvent) => {
      if (returning) {
        returning = false;
        return;
      }
      const to = placeOf(e.state);
      if (asked.current(here())) {
        if (to === null) window.history.pushState({ at: at.current }, "", hrefOf(latest.current));
        else if (to !== at.current) {
          returning = true;
          window.history.go(at.current - to);
        }
        return;
      }
      if (to !== null) at.current = to;
      show(here());
    };
    window.addEventListener("popstate", onPop);
    return () => window.removeEventListener("popstate", onPop);
  }, [show]);
  const go = useCallback<Go>(
    (change, replace = false) => {
      const next = { ...latest.current, ...change };
      const href = hrefOf(next);
      if (href !== window.location.pathname + window.location.search) {
        if (!replace) at.current++;
        window.history[replace ? "replaceState" : "pushState"]({ at: at.current }, "", href);
      }
      show(next);
    },
    [show],
  );
  return [route, go];
}

// A link's plain click is followed here, any other is the browser's. A row or
// card around it may have a click of its own, which this one is not.
const linkTo = (href: string, follow: () => void) => ({
  href,
  onClick: (e: MouseEvent) => {
    e.stopPropagation();
    if (e.metaKey || e.ctrlKey || e.shiftKey) return;
    e.preventDefault();
    follow();
  },
});
export const itemLink = (id: string, onOpen: (id: string) => void) => linkTo(itemPath(id), () => onOpen(id));
// itemPageLink leads to an item's own page, and keeps what is behind it.
export const itemPageLink = (id: string, go: Go) => linkTo(itemPath(id), () => go({ view: "item", item: id }));
export const routeLink = (next: Route, go: Go) => linkTo(hrefOf(next), () => go(next));

// openFrom opens an item where it was asked for: a new tab with the key a
// link has for it, or this page.
export const openFrom = (e: { metaKey: boolean; ctrlKey: boolean }, id: string, onOpen: (id: string) => void) => {
  if (e.metaKey || e.ctrlKey) window.open(itemPath(id), "_blank", "noopener");
  else onOpen(id);
};
