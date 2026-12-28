import { useCallback, useEffect, useMemo, useRef, useState, useSyncExternalStore, type CSSProperties } from "react";
import { SidebarInset, SidebarProvider } from "@/components/ui/sidebar";
import { Skeleton } from "@/components/ui/skeleton";
import { ALL, ApiError, api, type Deleted, type Meta, type Row, type Status } from "@/lib/api";
import { EpicTitles } from "@/lib/epics";
import { readPref, useChoice, useWidth, writePref } from "@/lib/prefs";
import { boardOf, isAll, useRoute, type Go, type View } from "@/lib/route";
import { STATUS_NAMES, recentlyDone } from "@/lib/status";
import { cn, counted } from "@/lib/utils";
import { AppSidebar } from "@/components/AppSidebar";
import { Board } from "@/components/Board";
import { DeleteProjectDialog } from "@/components/DeleteDialogs";
import { EpicsView, NoEpics } from "@/components/EpicsView";
import { FilterBar } from "@/components/FilterBar";
import { FRAMES, ItemDialog, ItemPage, ItemPanel, type Frame } from "@/components/ItemFrames";
import { ItemTable } from "@/components/ItemTable";
import { NewTaskDialog } from "@/components/NewTaskDialog";
import { EpicDialog, NewProjectDialog } from "@/components/ProjectDialogs";
import { ProjectHeader } from "@/components/ProjectHeader";
import { SearchDialog } from "@/components/SearchDialog";
import { TopBar } from "@/components/TopBar";
import { TrashView } from "@/components/TrashView";
import { Button } from "@/components/ui/button";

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
const UNSAVED = "Save or cancel what you are writing first";

// What a message offers to do with an item. It is done as the page is then,
// not as it was when the message came.
type Action = { does: "Undo" | "Open"; id: string };

export function App() {
  const [meta, setMeta] = useState<Meta | null>(null);
  const [rows, setRows] = useState<Row[] | null>(null);
  const [version, setVersion] = useState(0);
  // The form for a new task is open, perhaps from an epic it is to be in.
  const [creating, setCreating] = useState<{ epic?: Row; title?: string } | null>(null);
  const [newProject, setNewProject] = useState(false);
  const [newEpic, setNewEpic] = useState(false);
  const [noProject, setNoProject] = useState(""); // why the one in the address is not shown
  const [deletingProject, setDeletingProject] = useState(false);
  const projectMenu = useRef<HTMLButtonElement>(null);
  const [toast, setToast] = useState<{ msg: string; error: boolean; action?: Action } | null>(null);
  const toastTimer = useRef<number | undefined>(undefined);
  const say = useCallback((msg: string, error = false, action?: Action) => {
    setToast({ msg, error, action });
    window.clearTimeout(toastTimer.current);
    toastTimer.current = window.setTimeout(() => setToast(null), action ? 12000 : error ? 8000 : 3000);
  }, []);
  const [route, navigate] = useRoute((next) => {
    if ((next.item === route.item && next.view === route.view && next.project === route.project) || !document.querySelector("[data-dirty]")) return false;
    say(UNSAVED, true);
    return true;
  });
  const { view, item: itemId } = route;
  // The project shown: that of the item on a page of its own, the address's, or
  // the one shown last. It stays "" in a repository's own tracker.
  const [last, setLast] = useState(() => readPref("project") ?? "");
  const projects = meta?.projects ?? [];
  const hosted = meta?.hosted ?? false;
  // On a server an id in an address is typed in any case; the forms compare it.
  const filters = useMemo(() => (hosted ? { ...route.filters, epic: route.filters.epic.toUpperCase() } : route.filters), [hosted, route.filters]);
  const itsProject = view === "item" ? projects.find((p) => itemId?.toUpperCase().startsWith(p.key + "-"))?.key : undefined;
  const project = itsProject || route.project || (hosted ? last : "");
  const loadedMeta = meta !== null;
  const [searching, setSearching] = useState(false);
  const [sidebar, setSidebar] = useChoice("sidebar", ["open", "closed"], "open");
  const sidebarWidth = useWidth("sidebar-width", 288, 200, 480);
  const panelWidth = useWidth("panel-width", 620, 380, 1200);
  const [frame, setFrame] = useChoice("item-frame", FRAMES, "dialog");
  const wide = useWide();
  const lastView = useRef<View>("board"); // where a full page goes back to
  if (view !== "item") lastView.current = view;
  const onError = useCallback((msg: string) => say(msg, true), [say]);

  // Leaving an item would drop what is being written in it, so that waits.
  const go = useCallback<Go>(
    (next, replace) => {
      if ((("item" in next && next.item !== itemId) || ("view" in next && next.view !== view)) && unsaved()) {
        say(UNSAVED, true);
        return;
      }
      navigate(next, replace);
    },
    [navigate, say, itemId, view],
  );
  useEffect(() => {
    const onLeave = (e: BeforeUnloadEvent) => document.querySelector("[data-dirty]") !== null && e.preventDefault();
    window.addEventListener("beforeunload", onLeave);
    return () => window.removeEventListener("beforeunload", onLeave);
  }, []);

  useEffect(() => {
    if (!route.project) return;
    setLast(route.project);
    writePref("project", route.project);
  }, [route.project]);

  const changeFrame = (next: Frame) => {
    if (unsaved()) return say(UNSAVED, true);
    if (next === "page") return go({ view: "item" });
    setFrame(next);
    if (view === "item") go({ view: lastView.current });
  };

  const reload = useCallback(() => setVersion((v) => v + 1), []);

  useEffect(() => {
    let live = true;
    const show = (m: Meta) => live && setMeta(m);
    api
      .meta(project)
      .then((m) => {
        if (live) setNoProject("");
        show(m);
      })
      .catch((e: Error) => {
        if (!live) return;
        if (!(e instanceof ApiError && e.status === 404)) return say(e.message, true);
        setNoProject(e.message);
        api
          .meta(ALL)
          .then(show)
          .catch((e: Error) => live && say(e.message, true));
      });
    return () => {
      live = false;
    };
  }, [project, version, say]);

  // An address that names no project is for the one shown last.
  const unnamed = hosted && view !== "item" && !route.project;
  useEffect(() => {
    if (!unnamed || projects.length === 0) return;
    const known = isAll(last) || projects.some((p) => p.key === last);
    navigate({ project: known ? last : projects[0].key }, true);
  }, [unnamed, projects.length, last, navigate]);
  // What meta says is of the project shown only once that has loaded.
  const current = meta && (!hosted || (meta.project ?? ALL) === (project || ALL)) && !noProject ? meta : null;
  const name = isAll(project) ? "All projects" : (projects.find((p) => p.key === project)?.name ?? meta?.name ?? "taskroll");
  const several = hosted && isAll(project) ? projects : undefined; // to tell their items apart

  // The tab names the project, and the item when one is open, so several
  // boards and items open at once can be told apart. The server renders the
  // project's title for the first paint; this keeps it current.
  useEffect(() => {
    if (!meta) return;
    const base = name !== "taskroll" ? `${name} - taskroll` : "taskroll";
    document.title = itemId ? `${itemId} - ${base}` : base;
  }, [meta, name, itemId]);

  useEffect(() => {
    if ((view !== "board" && view !== "list") || !loadedMeta || unnamed) return;
    let live = true;
    api
      // The board always has a Done column, so it always asks for done
      // work and trims it to the recent window itself.
      .items(project, view === "board" ? { ...filters, all: true } : filters)
      .then((r) => live && setRows(r))
      .catch((e: Error) => live && !(e instanceof ApiError && e.status === 404) && say(e.message, true));
    return () => {
      live = false;
    };
  }, [project, filters, version, view, say, loadedMeta, unnamed]);
  useEffect(() => setRows(null), [project]); // another project's are not these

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

  // An item asked for by a former id goes on under its own. That leaves nothing
  // behind that is being written.
  const onResolved = useCallback((row: Row) => navigate({ item: row.id }, true), [navigate]);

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

  // Restores what is in the trash, from there or right after it was deleted.
  const restore = async (id: string) => {
    try {
      const { tasks } = await api.restore(id);
      say(`Restored ${id}${tasks ? ` and its ${counted(tasks, "task")}` : ""}`, false, { does: "Open", id });
    } catch (e) {
      say((e as Error).message, true);
    }
    reload();
  };
  const onDeleted = ({ id, tasks, project: of }: Deleted) => {
    if (view === "item") go(boardOf(of));
    else go({ item: null, filters: filters.epic === id ? { ...route.filters, epic: "" } : route.filters });
    say(`Deleted ${id}${tasks ? ` and its ${counted(tasks, "task")}` : ""}`, false, { does: "Undo", id });
    reload();
  };

  const itemProps = {
    meta,
    version,
    onOpen: openItem,
    onResolved,
    onChanged: (msg: string) => {
      say(msg);
      reload();
    },
    onError,
    go,
    onCreateIn: (epic: Row, title: string) => setCreating({ epic, title }),
    onSorted: reload,
    onDeleted,
    onRestore: (id: string) => void restore(id),
    wide,
    onFrame: changeFrame,
  };
  const beside = wide && frame === "panel";
  const noEpics = hosted && current !== null && (current.epics ?? []).length === 0;
  const createIn = !hosted ? "" : projects.some((p) => p.key === project) ? project : (projects[0]?.key ?? "");
  const onEpicCreated = (e: { id: string }) => {
    say(`Created ${e.id}`);
    reload();
  };
  const nothing = hosted && (noProject !== "" || projects.length === 0);

  return (
    <EpicTitles epics={current?.epics}>
      <SidebarProvider
        open={sidebar === "open"}
        onOpenChange={(o) => setSidebar(o ? "open" : "closed")}
        style={{ "--sidebar-width": `${sidebarWidth.px}px` } as CSSProperties}
        className="h-dvh min-h-0 flex-col"
      >
        <TopBar meta={meta} canCreate={meta !== null && (!hosted || projects.length > 0)} onSearch={() => setSearching(true)} onCreate={() => setCreating({})} onError={onError} />
        <div className="flex min-h-0 flex-1">
          <AppSidebar meta={current} hosted={hosted} projects={projects} current={project} route={route} go={go} width={sidebarWidth} onNewProject={() => setNewProject(true)} onNewEpic={() => setNewEpic(true)} onOpen={openItem} />
          <SidebarInset className="min-h-0 min-w-0">
            {view !== "item" && !nothing && (
              <ProjectHeader
                name={name}
                route={route}
                go={go}
                hosted={hosted}
                menu={projectMenu}
                onDelete={() => setDeletingProject(true)}
                onRename={
                  hosted && current?.project
                    ? async (to) => {
                        await api.renameProject(project, to);
                        reload();
                      }
                    : undefined
                }
              />
            )}

            {view === "item" && itemId ? (
              <ItemPage {...itemProps} id={itemId} back={boardOf(project)} />
            ) : nothing ? (
              <div className="m-auto grid max-w-sm justify-items-center gap-3 p-6 text-center">
                <h1 className="text-lg font-semibold first-letter:uppercase">{noProject || "No projects yet"}</h1>
                <p className="text-sm text-muted-foreground">
                  {noProject ? "It does not exist, or you may not see it." : "A project holds epics and tasks, numbered by a key of its own."}
                </p>
                {noProject && projects.length > 0 ? (
                  <Button onClick={() => go(boardOf(ALL))}>All projects</Button>
                ) : (
                  <Button onClick={() => setNewProject(true)}>Create {noProject ? "a" : "the first"} project</Button>
                )}
              </div>
            ) : (
              <div className="flex min-h-0 flex-1 flex-col gap-4 px-4 pt-4 pb-4 sm:px-6">
                {view === "trash" ? (
                  <TrashView key={project} project={project} projects={several} version={version} onRestore={restore} />
                ) : view === "epics" ? (
                  <EpicsView key={project} project={project} projects={several} hosted={hosted} sortable={hosted || !!current?.project} version={version} go={go} onNewEpic={() => setNewEpic(true)} onOpen={openItem} onSorted={reload} onError={onError} />
                ) : (
                  <>
                    {current && <FilterBar meta={current} filters={filters} count={boardRows?.length} onChange={(f, replace) => go({ filters: f }, replace)} />}
                    {!rows ? (
                      <div className="grid flex-1 grid-cols-1 gap-4 sm:grid-cols-3">
                        {[0, 1, 2].map((i) => (
                          <Skeleton key={i} className="h-64 rounded-xl" />
                        ))}
                      </div>
                    ) : rows.length === 0 && noEpics ? (
                      <div className="m-auto grid justify-items-center gap-3 text-center">
                        <NoEpics onCreate={() => setNewEpic(true)} />
                      </div>
                    ) : view === "board" ? (
                      <Board
                        rows={boardRows ?? []}
                        projects={several}
                        only={filters.status}
                        showDone={filters.all}
                        hiddenDone={hiddenDone}
                        onShowAllDone={() => go({ filters: { ...filters, all: true } })}
                        onOpen={openItem}
                        onCreate={() => setCreating({})}
                        onMove={(row, status) => void move(row, status)}
                      />
                    ) : (
                      <ItemTable rows={rows} projects={several} onOpen={openItem} />
                    )}
                  </>
                )}
              </div>
            )}
          </SidebarInset>
          {view !== "item" && itemId && beside && <ItemPanel {...itemProps} id={itemId} width={panelWidth} onClose={() => go({ item: null })} />}
        </div>

        {hosted && (
          <NewProjectDialog
            open={newProject}
            projects={projects}
            onOpenChange={setNewProject}
            onCreated={(p) => {
              setNewProject(false);
              say(`Created ${p.name}`);
              reload();
              go(boardOf(p.key));
            }}
          />
        )}

        {hosted && projects.some((p) => p.key === project) && (
          <DeleteProjectDialog
            open={deletingProject}
            project={project}
            name={name}
            menu={projectMenu}
            onOpenChange={setDeletingProject}
            onDeleted={() => {
              go(boardOf(ALL)); // which is then the one remembered
              say(`Deleted the project ${name}`);
              reload();
            }}
          />
        )}

        {hosted && (
          <EpicDialog
            open={newEpic}
            project={createIn}
            projects={createIn === project ? undefined : projects}
            onOpenChange={setNewEpic}
            onSaved={(e) => {
              setNewEpic(false);
              onEpicCreated(e);
            }}
          />
        )}

        {meta && (
          <NewTaskDialog
            open={creating !== null}
            meta={meta}
            version={version}
            defaultProject={(hosted && creating?.epic?.project) || createIn}
            defaultEpic={creating?.epic?.id ?? filters.epic}
            defaultTitle={creating?.title}
            onOpenChange={(o) => !o && setCreating(null)}
            onCreated={(row) => {
              setCreating(null);
              say(`Added ${row.id}`);
              reload();
              if (!creating?.epic) openItem(row.id); // else it is in the list there
            }}
            onEpicCreated={onEpicCreated}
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
              {toast.action && (
                <Button
                  size="sm"
                  variant="ghost"
                  className="-my-1 -mr-2 ml-3 text-primary"
                  onClick={() => {
                    const { does, id } = toast.action!;
                    setToast(null);
                    if (does === "Undo") void restore(id);
                    else openItem(id);
                  }}
                >
                  {toast.action.does}
                </Button>
              )}
            </div>
          )}
        </div>
      </SidebarProvider>
    </EpicTitles>
  );
}
