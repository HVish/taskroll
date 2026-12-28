import { useEffect, useState } from "react";
import { ChevronRight, Pencil, Plus, Zap } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Skeleton } from "@/components/ui/skeleton";
import { api, type Epic, type Project, type Row } from "@/lib/api";
import { EpicIcon } from "@/lib/epics";
import { NO_FILTERS, hrefOf, openFrom, type Go, type Route } from "@/lib/route";
import { cn } from "@/lib/utils";
import { ItemState, SizeBadge } from "./ItemBadges";
import { Markdown } from "./Markdown";
import { EpicDialog } from "./ProjectDialogs";
import { ProjectTag } from "./ProjectHeader";
import { StatusLozenge, TypeIcon } from "./StatusIcon";

const share = (n: number, total: number) => (total ? Math.round((n / total) * 100) : 0);

// Progress is what is done and, beside it, what is being worked on.
function Progress({ name, done, active, total }: { name: string; done: number; active: number; total: number }) {
  return (
    <div
      role="progressbar"
      aria-label={`${name}: ${done} of ${total} done, ${active} in progress`}
      title={`${done} done, ${active} in progress, ${total - done - active} to do`}
      aria-valuenow={share(done, total)}
      aria-valuemin={0}
      aria-valuemax={100}
      className="flex h-2 min-w-0 flex-1 overflow-hidden rounded-full bg-foreground/10"
    >
      <span className="bg-emerald-600 transition-[width] dark:bg-emerald-500" style={{ width: `${share(done, total)}%` }} />
      <span className="bg-sky-500 transition-[width]" style={{ width: `${share(active, total)}%` }} />
    </div>
  );
}

// The columns of the tree: name, status, state, size or progress.
const GRID = "grid items-center gap-3 px-3 sm:grid-cols-[minmax(0,1fr)_16rem_4.5rem]";

function EpicRow({ epic: e, projects, items, open, onToggle, onEdit, onOpen, go, hosted }: { epic: Epic; hosted: boolean; projects?: Project[]; items: Row[] | null; open: boolean; onToggle: () => void; onEdit: () => void; onOpen: (id: string) => void; go: Go }) {
  const total = e.done + e.open;
  const board: Route = { view: "board", project: e.project && hosted ? e.project : "", item: null, filters: { ...NO_FILTERS, epic: e.id, all: true } };
  return (
    <li className="group border-b last:border-b-0">
      <div className={cn(GRID, "relative min-h-12 py-2 hover:bg-accent/60")}>
        <div className="flex min-w-0 items-center gap-2">
          {/* The button covers the row; the link to the board is above it. */}
          <button
            type="button"
            aria-expanded={open}
            onClick={onToggle}
            className="flex min-w-0 items-center gap-2 text-left outline-none after:absolute after:inset-0 focus-visible:after:ring-2 focus-visible:after:ring-ring focus-visible:after:ring-inset"
          >
            <ChevronRight aria-hidden className={cn("size-4 shrink-0 text-muted-foreground transition-transform", open && "rotate-90")} />
            <EpicIcon id={e.id} />
            <span className="truncate text-sm font-semibold">{e.title}</span>
            {projects && <ProjectTag brief projects={projects} id={e.project} />}
          </button>
          <a
            href={hrefOf(board)}
            onClick={(ev) => {
              if (ev.metaKey || ev.ctrlKey || ev.shiftKey) return;
              ev.preventDefault();
              go(board);
            }}
            className="relative ml-1 shrink-0 text-xs font-medium text-primary opacity-0 group-hover:opacity-100 hover:underline focus-visible:opacity-100 max-sm:opacity-100"
          >
            Open board
          </a>
          {hosted && (
            <button
              type="button"
              onClick={onEdit}
              aria-label={`Edit ${e.title}`}
              title="Edit the title and description"
              className="relative shrink-0 rounded-md p-1 text-muted-foreground opacity-0 group-hover:opacity-100 hover:bg-muted hover:text-foreground focus-visible:opacity-100 max-sm:opacity-100"
            >
              <Pencil aria-hidden className="size-3.5" />
            </button>
          )}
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
export function EpicsView({ project, projects, hosted, version, go, onNewEpic, onChanged, onOpen, onError }: { project: string; projects?: Project[]; hosted: boolean; version: number; go: Go; onNewEpic: () => void; onChanged: (msg: string) => void; onOpen: (id: string) => void; onError: (msg: string) => void }) {
  const [epics, setEpics] = useState<Epic[] | null>(null);
  const [rows, setRows] = useState<Row[] | null>(null);
  const [open, setOpen] = useState<Set<string>>(new Set());
  const [editing, setEditing] = useState<Epic | null>(null);
  useEffect(() => {
    let live = true;
    Promise.all([api.epics(project), api.items(project, { ...NO_FILTERS, all: true })])
      .then(([e, r]) => {
        if (!live) return;
        setEpics(e);
        setRows(r.filter((x) => x.status !== "dropped"));
      })
      .catch((e: Error) => live && onError(e.message));
    return () => {
      live = false;
    };
  }, [project, version, onError]);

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
            <span className="pl-6">Epic</span>
            <span>Progress</span>
            <span className="text-right">Done</span>
          </div>
          <ul>
            {epics.map((e) => (
              <EpicRow key={e.id} epic={e} projects={projects} hosted={hosted} items={rows && rows.filter((r) => r.epic === e.id)} open={open.has(e.id)} onToggle={() => toggle(e.id)} onEdit={() => setEditing(e)} onOpen={onOpen} go={go} />
            ))}
          </ul>
        </div>
      </div>
      <EpicDialog
        open={editing !== null}
        epic={editing ?? undefined}
        onOpenChange={() => setEditing(null)}
        onSaved={(e) => {
          setEditing(null);
          onChanged(`Saved ${e.id}`);
        }}
      />
    </>
  );
}
