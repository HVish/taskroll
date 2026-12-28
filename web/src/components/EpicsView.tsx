import { useEffect, useState } from "react";
import { ChevronRight, Plus, Zap } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Skeleton } from "@/components/ui/skeleton";
import { api, type Epic, type Project, type Row } from "@/lib/api";
import { EpicIcon } from "@/lib/epics";
import { NO_FILTERS, epicBoard, itemLink, openFrom, routeLink, type Go } from "@/lib/route";
import { cn } from "@/lib/utils";
import { ItemState, SizeBadge } from "./ItemBadges";
import { Markdown } from "./Markdown";
import { Progress, share } from "./Progress";
import { ProjectTag } from "./ProjectHeader";
import { DropLine, SortHandle, SortSaid, useSorting } from "./Sorting";
import { StatusLozenge, TypeIcon } from "./StatusIcon";

// The columns of the tree: name, status, state, size or progress.
const GRID = "grid items-center gap-3 px-3 sm:grid-cols-[minmax(0,1fr)_16rem_4.5rem]";

function EpicRow({ epic: e, projects, items, open, onToggle, onOpen, go, hosted, sorting }: { sorting?: ReturnType<typeof useSorting>; epic: Epic; hosted: boolean; projects?: Project[]; items: Row[] | null; open: boolean; onToggle: () => void; onOpen: (id: string) => void; go: Go }) {
  const total = e.done + e.open;
  const board = epicBoard(hosted ? (e.project ?? "") : "", e.id);
  return (
    <li data-sort={e.id} className={cn("group group/row relative border-b last:border-b-0", sorting?.drag?.id === e.id && "opacity-50")}>
      {sorting && <DropLine id={e.id} sorting={sorting} />}
      <div className={cn(GRID, "relative min-h-12 py-2 hover:bg-accent/60")}>
        <div className="flex min-w-0 items-center gap-2">
          {sorting && <SortHandle id={e.id} sorting={sorting} className="relative -ml-2 shrink-0" />}
          {/* The button covers the row; the links are above it. */}
          <button
            type="button"
            aria-expanded={open}
            aria-label={`Items of ${e.title}`}
            onClick={onToggle}
            className="outline-none after:absolute after:inset-0 focus-visible:after:ring-2 focus-visible:after:ring-ring focus-visible:after:ring-inset"
          >
            <ChevronRight aria-hidden className={cn("size-4 shrink-0 text-muted-foreground transition-transform", open && "rotate-90")} />
          </button>
          <EpicIcon id={e.id} />
          <a {...itemLink(e.id, onOpen)} title={`Open ${e.id}`} className="relative truncate rounded-sm text-sm font-semibold outline-none hover:underline focus-visible:ring-2 focus-visible:ring-ring">
            {e.title}
          </a>
          {projects && <ProjectTag brief projects={projects} id={e.project} />}
          <a
            {...routeLink(board, go)}
            className="relative ml-1 shrink-0 text-xs font-medium text-primary opacity-0 group-hover:opacity-100 hover:underline focus-visible:opacity-100 max-sm:opacity-100"
          >
            Show on board
          </a>
        </div>
        <div className="flex items-center gap-3 max-sm:pl-6">
          <Progress name={e.title} done={e.done} active={e.active} total={total} />
          <span className="w-9 text-right text-xs font-medium tabular-nums">{share(e.done, total)}%</span>
        </div>
        <span className="text-right text-xs text-muted-foreground tabular-nums max-sm:hidden">
          {e.done} of {total}
        </span>
      </div>
      {open && (
        <div className="border-t bg-muted/35">
          {e.intro?.trim() && <Markdown text={e.intro} className="max-w-3xl px-3 py-3 text-muted-foreground sm:pl-15" />}
          {!items ? (
            <Skeleton className="m-3 h-16" />
          ) : (
            <ul>
              {items.map((row) => (
                <li key={row.id} className="border-t border-border/60 first:border-t-0">
                  <button
                    type="button"
                    onClick={(e) => openFrom(e, row.id, onOpen)}
                    className={cn(
                      GRID,
                      "min-h-9 w-full py-1.5 text-left text-sm outline-none hover:bg-accent focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-inset max-sm:grid-cols-[minmax(0,1fr)_auto]",
                    )}
                  >
                    <span className="flex min-w-0 items-center gap-2 pl-6 sm:pl-12">
                      <TypeIcon type={row.type} />
                      <span className={cn("shrink-0 text-xs font-medium text-muted-foreground", row.status === "done" && "line-through")}>{row.id}</span>
                      <span className="truncate" title={row.title}>
                        {row.title}
                      </span>
                    </span>
                    <span className="flex items-center gap-3">
                      <StatusLozenge status={row.status} />
                      <span className="max-sm:hidden">
                        <ItemState row={row} />
                      </span>
                    </span>
                    <span className="justify-self-end max-sm:hidden">{row.size && <SizeBadge size={row.size} />}</span>
                  </button>
                </li>
              ))}
              {items.length === 0 && <li className="px-3 py-3 text-sm text-muted-foreground sm:pl-15">No tasks yet</li>}
            </ul>
          )}
        </div>
      )}
    </li>
  );
}

// NoEpics offers a project its first epic.
export function NoEpics({ onCreate }: { onCreate: () => void }) {
  return (
    <>
      <p className="max-w-sm text-sm text-muted-foreground">There are no epics yet. An epic is a piece of work that tasks belong to, so it comes first.</p>
      <Button onClick={onCreate}>Create epic</Button>
    </>
  );
}

// EpicsView is the epics as a tree: each opens to its tasks.
export function EpicsView({ project, projects, hosted, sortable, version, go, onNewEpic, onOpen, onSorted, onError }: { project: string; projects?: Project[]; hosted: boolean; sortable: boolean; version: number; go: Go; onNewEpic: () => void; onOpen: (id: string) => void; onSorted: () => void; onError: (msg: string) => void }) {
  const [epics, setEpics] = useState<Epic[] | null>(null);
  const [rows, setRows] = useState<Row[] | null>(null);
  const [open, setOpen] = useState<Set<string>>(new Set());
  const sorting = useSorting({
    ids: (epics ?? []).map((e) => e.id),
    lane: (id) => epics?.find((e) => e.id === id)?.project ?? "", // each project has an order of its own
    apply: (ids) => setEpics((was) => was && ids.flatMap((id) => was.find((e) => e.id === id) ?? [])),
    onSettled: onSorted,
    onError,
  });
  const { pending } = sorting;
  useEffect(() => {
    let live = true;
    Promise.all([api.epics(project), api.items(project, { ...NO_FILTERS, all: true })])
      .then(([e, r]) => {
        if (!live) return;
        if (!pending.current) setEpics(e); // else it may be from before the move
        setRows(r.filter((x) => x.status !== "dropped"));
      })
      .catch((e: Error) => live && onError(e.message));
    return () => {
      live = false;
    };
  }, [project, version, onError, pending]);

  if (!epics) return <Skeleton className="h-64 rounded-2xl" />;
  if (epics.length === 0) {
    return (
      <div className="m-auto grid justify-items-center gap-2 text-center">
        <Zap aria-hidden className="size-8 text-muted-foreground/50" />
        {hosted ? (
          <NoEpics onCreate={onNewEpic} />
        ) : (
          <p className="text-sm text-muted-foreground">
            There are no epics yet. Create one with <code className="font-mono">taskroll epic new</code>.
          </p>
        )}
      </div>
    );
  }
  const all = epics.every((e) => open.has(e.id));
  const toggle = (id: string) =>
    setOpen((was) => {
      const now = new Set(was);
      if (!now.delete(id)) now.add(id);
      return now;
    });
  return (
    <>
      <div className="flex items-center gap-2">
        <Button variant="outline" onClick={() => setOpen(new Set(all ? [] : epics.map((e) => e.id)))}>
          {all ? "Collapse all" : "Expand all"}
        </Button>
        {hosted && (
          <Button variant="outline" onClick={onNewEpic}>
            <Plus data-icon="inline-start" /> Create epic
          </Button>
        )}
        <span className="ml-auto text-xs text-muted-foreground tabular-nums">{epics.length === 1 ? "1 epic" : `${epics.length} epics`}</span>
      </div>
      <div className="min-h-0 flex-1 overflow-y-auto">
        <div className="rounded-2xl border bg-card">
          <div className={cn(GRID, "border-b py-2 text-xs font-medium text-muted-foreground max-sm:hidden")}>
            <span className={sortable ? "pl-9" : "pl-6"}>Epic</span>
            <span>Progress</span>
            <span className="text-right">Done</span>
          </div>
          <ul data-sorting>
            {epics.map((e) => (
              <EpicRow key={e.id} epic={e} projects={projects} hosted={hosted} sorting={sortable ? sorting : undefined} items={rows && rows.filter((r) => r.epic === e.id)} open={open.has(e.id)} onToggle={() => toggle(e.id)} onOpen={onOpen} go={go} />
            ))}
          </ul>
        </div>
        <SortSaid sorting={sorting} />
      </div>
    </>
  );
}
