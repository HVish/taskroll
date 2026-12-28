import { useCallback, useEffect, useRef, useState, useSyncExternalStore, type CSSProperties } from "react";
import { SidebarInset, SidebarProvider } from "@/components/ui/sidebar";
import { Skeleton } from "@/components/ui/skeleton";
import { api, type Meta, type Row, type Status } from "@/lib/api";
import { EpicTitles } from "@/lib/epics";
import { useChoice, useWidth } from "@/lib/prefs";
import { useRoute, type Go, type View } from "@/lib/route";
import { STATUS_NAMES, recentlyDone } from "@/lib/status";
import { cn } from "@/lib/utils";
import { AppSidebar } from "@/components/AppSidebar";
import { Board } from "@/components/Board";
import { EpicsView } from "@/components/EpicsView";
import { FilterBar } from "@/components/FilterBar";
import { FRAMES, ItemDialog, ItemPage, ItemPanel, type Frame } from "@/components/ItemFrames";
import { ItemTable } from "@/components/ItemTable";
import { NewTaskDialog } from "@/components/NewTaskDialog";
import { ProjectHeader } from "@/components/ProjectHeader";
import { SearchDialog } from "@/components/SearchDialog";
import { TopBar } from "@/components/TopBar";

// Beside the view there is room for a panel; below this there is not.
const WIDE = window.matchMedia("(min-width: 1024px)");
const useWide = () =>
  useSyncExternalStore(
    (changed) => {
      WIDE.addEventListener("change", changed);
      return () => WIDE.removeEventListener("change", changed);
    },
    () => WIDE.matches,
  );

// Text that is not saved yet, in the item on show.
const unsaved = () => document.querySelector("[data-item] [data-dirty]") !== null;

export function App() {
  const [meta, setMeta] = useState<Meta | null>(null);
  const [rows, setRows] = useState<Row[] | null>(null);
  const [version, setVersion] = useState(0);
  const [creating, setCreating] = useState(false);
  const [toast, setToast] = useState<{ msg: string; error: boolean } | null>(null);
  const [route, navigate] = useRoute();
  const { view, item: itemId, filters } = route;
  const [searching, setSearching] = useState(false);
  const [sidebar, setSidebar] = useChoice("sidebar", ["open", "closed"], "open");
  const sidebarWidth = useWidth("sidebar-width", 288, 200, 480);
  const panelWidth = useWidth("panel-width", 620, 380, 1200);
  const [frame, setFrame] = useChoice("item-frame", FRAMES, "dialog");
  const wide = useWide();
  const lastView = useRef<View>("board"); // where a full page goes back to
  if (view !== "item") lastView.current = view;
  const toastTimer = useRef<number | undefined>(undefined);

  const say = useCallback((msg: string, error = false) => {
    setToast({ msg, error });
    window.clearTimeout(toastTimer.current);
    toastTimer.current = window.setTimeout(() => setToast(null), error ? 8000 : 3000);
  }, []);

  const onError = useCallback((msg: string) => say(msg, true), [say]);

  // Leaving an item would drop what is being written in it, so that waits.
  const go = useCallback<Go>(
    (next, replace) => {
      if ((("item" in next && next.item !== itemId) || ("view" in next && next.view !== view)) && unsaved()) {
        say("Save or cancel what you are writing first", true);
        return;
      }
      navigate(next, replace);
    },
    [navigate, say, itemId, view],
  );
  useEffect(() => {
    const onLeave = (e: BeforeUnloadEvent) => unsaved() && e.preventDefault();
    window.addEventListener("beforeunload", onLeave);
    return () => window.removeEventListener("beforeunload", onLeave);
  }, []);

  const changeFrame = (next: Frame) => {
    if (unsaved()) return say("Save or cancel what you are writing first", true);
    if (next === "page") return go({ view: "item" });
    setFrame(next);
    if (view === "item") go({ view: lastView.current });
  };

  const reload = useCallback(() => setVersion((v) => v + 1), []);

  useEffect(() => {
    api
      .meta()
      .then(setMeta)
      .catch((e: Error) => say(e.message, true));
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

  // An item opens over or beside the current view; from an item's own page,
  // on the other item's page.
  const openItem = useCallback((id: string) => go({ item: id }), [go]);

  const boardRows =
    rows && view === "board" ? rows.filter((r) => (r.status !== "dropped" || filters.status === "dropped") && (filters.all || r.status !== "done" || recentlyDone(r.done, r.closed_at))) : rows;
  const hiddenDone = rows && view === "board" && !filters.all ? rows.filter((r) => r.status === "done" && !recentlyDone(r.done, r.closed_at)).length : 0;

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
    wide,
    onFrame: changeFrame,
  };
  const beside = wide && frame === "panel";

  return (
    <EpicTitles epics={meta?.epics}>
      <SidebarProvider
        open={sidebar === "open"}
        onOpenChange={(o) => setSidebar(o ? "open" : "closed")}
        style={{ "--sidebar-width": `${sidebarWidth.px}px` } as CSSProperties}
        className="h-dvh min-h-0 flex-col"
      >
        <TopBar meta={meta} onSearch={() => setSearching(true)} onCreate={() => setCreating(true)} onError={onError} />
        <div className="flex min-h-0 flex-1">
          <AppSidebar meta={meta} route={route} go={go} width={sidebarWidth} />
          <SidebarInset className="min-h-0 min-w-0">
            {view !== "item" && <ProjectHeader name={meta?.name || "taskroll"} route={route} go={go} />}

            {view === "item" && itemId ? (
              <ItemPage {...itemProps} id={itemId} go={go} />
            ) : (
              <div className="flex min-h-0 flex-1 flex-col gap-4 px-4 pt-4 pb-4 sm:px-6">
                {view === "epics" ? (
                  <EpicsView version={version} go={go} onOpen={openItem} onError={onError} />
                ) : (
                  <>
                    {meta && <FilterBar meta={meta} filters={filters} count={boardRows?.length} onChange={(f, replace) => go({ filters: f }, replace)} />}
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
                        onCreate={() => setCreating(true)}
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
          {view !== "item" && itemId && beside && <ItemPanel {...itemProps} id={itemId} width={panelWidth} onClose={() => go({ item: null })} />}
        </div>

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

        <ItemDialog {...itemProps} id={view === "item" || beside ? null : itemId} onClose={() => go({ item: null })} />

        <div aria-live="polite" role="status" className="pointer-events-none fixed right-4 bottom-4 z-[60] flex justify-end">
          {toast && (
            <div
              className={cn("pointer-events-auto max-w-sm rounded-xl border bg-popover px-4 py-2.5 text-sm text-popover-foreground shadow-lg", toast.error && "border-destructive/50 text-destructive")}
            >
              {toast.msg}
            </div>
          )}
        </div>
      </SidebarProvider>
    </EpicTitles>
  );
}
