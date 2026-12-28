import { useCallback, useEffect, useRef, useState } from "react";
import { Plus, Search } from "lucide-react";
import { Button } from "@/components/ui/button";
import { SidebarInset, SidebarProvider, SidebarTrigger } from "@/components/ui/sidebar";
import { Skeleton } from "@/components/ui/skeleton";
import { api, type Meta, type Row, type Status } from "@/lib/api";
import { useRoute } from "@/lib/route";
import { STATUS_NAMES, recentlyDone } from "@/lib/status";
import { cn } from "@/lib/utils";
import { AppSidebar } from "@/components/AppSidebar";
import { Board } from "@/components/Board";
import { EpicsView } from "@/components/EpicsView";
import { FilterBar } from "@/components/FilterBar";
import { ItemPage, ItemSheet } from "@/components/ItemSheet";
import { ItemTable } from "@/components/ItemTable";
import { NewTaskDialog } from "@/components/NewTaskDialog";
import { SearchDialog } from "@/components/SearchDialog";

const VIEW_NAMES = { board: "Board", list: "List", epics: "Epics", item: "" };

// Whether the sidebar is folded is a per-viewer convenience; storage can be
// missing or throw.
const SIDEBAR = "taskroll.sidebar";
function storedSidebar(): boolean {
  try {
    return localStorage.getItem(SIDEBAR) !== "closed";
  } catch {
    return true;
  }
}

const APPLE = /Mac|iPhone|iPad/.test(navigator.platform);

export function App() {
  const [meta, setMeta] = useState<Meta | null>(null);
  const [rows, setRows] = useState<Row[] | null>(null);
  const [version, setVersion] = useState(0);
  const [creating, setCreating] = useState(false);
  const [toast, setToast] = useState<{ msg: string; error: boolean } | null>(null);
  const [route, go] = useRoute();
  const { view, item: itemId, filters } = route;
  const [searching, setSearching] = useState(false);
  const [sidebar, setSidebar] = useState(storedSidebar);
  const toastTimer = useRef<number | undefined>(undefined);

  const say = useCallback((msg: string, error = false) => {
    setToast({ msg, error });
    window.clearTimeout(toastTimer.current);
    toastTimer.current = window.setTimeout(() => setToast(null), error ? 8000 : 3000);
  }, []);

  const onError = useCallback((msg: string) => say(msg, true), [say]);
  const reload = useCallback(() => setVersion((v) => v + 1), []);

  useEffect(() => {
    api.meta().then(setMeta).catch((e: Error) => say(e.message, true));
  }, [version, say]);

  // The tab names the project, and the item when one is open, so several
  // boards and items open at once can be told apart. The server renders the
  // project's title for the first paint; this keeps it current.
  useEffect(() => {
    if (!meta) return;
    const base = meta.name ? `${meta.name} - taskroll` : "taskroll";
    document.title = itemId ? `${itemId} - ${base}` : base;
  }, [meta, itemId]);

  useEffect(() => {
    if (view !== "board" && view !== "list") return;
    let live = true;
    api
      // The board always has a Done column, so it always asks for done
      // work and trims it to the recent window itself.
      .items(view === "board" ? { ...filters, all: true } : filters)
      .then((r) => live && setRows(r))
      .catch((e: Error) => live && say(e.message, true));
    return () => {
      live = false;
    };
  }, [filters, version, view, say]);

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.key.toLowerCase() === "k" && (e.metaKey || e.ctrlKey) && !e.altKey && !e.shiftKey) {
        e.preventDefault();
        setSearching((s) => !s);
      }
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, []);

  // The CLI or another agent may change the records at any time.
  useEffect(() => {
    const t = window.setInterval(() => {
      if (!document.hidden && !creating) reload();
    }, 10000);
    return () => window.clearInterval(t);
  }, [creating, reload]);

  const foldSidebar = (open: boolean) => {
    setSidebar(open);
    try {
      localStorage.setItem(SIDEBAR, open ? "open" : "closed");
    } catch {
      /* storage unavailable: the choice lasts this visit only */
    }
  };

  // An item opens in the panel over the current view; from an item's own
  // page, on the other item's page.
  const openItem = useCallback((id: string) => go({ item: id }), [go]);

  const boardRows =
    rows && view === "board" ? rows.filter((r) => (r.status !== "dropped" || filters.status === "dropped") && (filters.all || r.status !== "done" || recentlyDone(r.done, r.closed_at))) : rows;
  const hiddenDone =
    rows && view === "board" && !filters.all ? rows.filter((r) => r.status === "done" && !recentlyDone(r.done, r.closed_at)).length : 0;

  const move = async ({ id, status: from }: Row, status: Status) => {
    try {
      await api.setStatus(id, from, status);
      say(`${id} is ${STATUS_NAMES[status].toLowerCase()}`);
    } catch (e) {
      say((e as Error).message, true);
    }
    reload();
  };

  const itemProps = {
    meta,
    version,
    onOpen: openItem,
    onChanged: (msg: string) => {
      say(msg);
      reload();
    },
    onError,
  };

  return (
    <SidebarProvider open={sidebar} onOpenChange={foldSidebar} className="h-dvh min-h-0">
      <AppSidebar meta={meta} route={route} go={go} onError={onError} />
      <SidebarInset className="min-h-0 min-w-0">
        <header className="flex items-center gap-2 border-b px-3 py-2.5 sm:px-4">
          <SidebarTrigger />
          <span className="truncate text-sm font-medium">{VIEW_NAMES[view] || itemId}</span>
          <Button variant="outline" className="ml-auto text-muted-foreground sm:w-56 sm:justify-start" onClick={() => setSearching(true)} aria-label="Search ids and titles">
            <Search data-icon="inline-start" />
            <span className="hidden sm:inline">Search</span>
            <kbd className="ml-auto hidden font-sans text-xs sm:inline">{APPLE ? "⌘K" : "Ctrl K"}</kbd>
          </Button>
          <Button onClick={() => setCreating(true)} disabled={!meta}>
            <Plus data-icon="inline-start" /> New task
          </Button>
        </header>

        {view === "item" && itemId ? (
          <ItemPage {...itemProps} id={itemId} />
        ) : (
          <div className="flex min-h-0 flex-1 flex-col gap-4 px-3 py-4 sm:px-4">
            {view === "epics" ? (
              <EpicsView version={version} go={go} onError={onError} />
            ) : (
              <>
                {meta && (
                  <div className="flex flex-wrap items-center justify-between gap-2">
                    <FilterBar meta={meta} filters={filters} onChange={(f, replace) => go({ filters: f }, replace)} />
                    {boardRows && <span className="text-xs text-muted-foreground tabular-nums">{boardRows.length} item(s)</span>}
                  </div>
                )}
                {!rows ? (
                  <div className="grid flex-1 grid-cols-1 gap-4 sm:grid-cols-3">
                    {[0, 1, 2].map((i) => (
                      <Skeleton key={i} className="h-64 rounded-xl" />
                    ))}
                  </div>
                ) : view === "board" ? (
                  <Board
                    rows={boardRows ?? []}
                    only={filters.status}
                    showDone={filters.all}
                    hiddenDone={hiddenDone}
                    onShowAllDone={() => go({ filters: { ...filters, all: true } })}
                    onOpen={openItem}
                    onMove={(row, status) => void move(row, status)}
                  />
                ) : (
                  <ItemTable rows={rows} onOpen={openItem} />
                )}
              </>
            )}
          </div>
        )}
      </SidebarInset>

      {meta && (
        <NewTaskDialog
          open={creating}
          meta={meta}
          defaultEpic={filters.epic}
          onOpenChange={setCreating}
          onCreated={(row) => {
            setCreating(false);
            say(`Added ${row.id}`);
            reload();
            openItem(row.id);
          }}
        />
      )}

      <SearchDialog open={searching} onOpenChange={setSearching} onOpen={openItem} onError={onError} />

      <ItemSheet {...itemProps} id={view === "item" ? null : itemId} onOpenPage={() => go({ view: "item" })} onClose={() => go({ item: null })} />

      <div aria-live="polite" role="status" className="pointer-events-none fixed right-4 bottom-4 z-[60] flex justify-end">
        {toast && (
          <div
            className={cn(
              "pointer-events-auto max-w-sm rounded-lg border bg-popover px-4 py-2.5 text-sm text-popover-foreground shadow-lg",
              toast.error && "border-destructive/50 text-destructive",
            )}
          >
            {toast.msg}
          </div>
        )}
      </div>
    </SidebarProvider>
  );
}
