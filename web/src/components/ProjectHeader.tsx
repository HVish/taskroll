import { useEffect, useRef, useState, type FormEvent, type RefObject } from "react";
import { Columns3, Ellipsis, Layers, List, Pencil, Trash2, Zap } from "lucide-react";
import { Button } from "@/components/ui/button";
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuSeparator, DropdownMenuTrigger } from "@/components/ui/dropdown-menu";
import { Input } from "@/components/ui/input";
import { ALL, type Project } from "@/lib/api";
import { NO_FILTERS, boardOf, isAll, routeLink, trashOf, type Go, type Route } from "@/lib/route";
import { cn } from "@/lib/utils";
import { Crumb } from "./Crumb";

const VIEWS = [
  { view: "board", name: "Board", Icon: Columns3 },
  { view: "list", name: "List", Icon: List },
  { view: "epics", name: "Epics", Icon: Zap },
] as const;

export function ProjectIcon({ name, className }: { name: string; className?: string }) {
  return (
    <span aria-hidden className={cn("grid size-6 shrink-0 place-items-center rounded-lg bg-primary text-xs font-bold text-primary-foreground uppercase", className)}>
      {name.slice(0, 1)}
    </span>
  );
}

export function AllIcon({ className }: { className?: string }) {
  return (
    <span aria-hidden className={cn("grid size-6 shrink-0 place-items-center rounded-lg bg-foreground/10 text-foreground", className)}>
      <Layers className="size-3.5" />
    </span>
  );
}

// ProjectTag names an item's project where items of several are shown; brief
// is its icon alone on a phone.
export function ProjectTag({ projects, id, brief }: { projects: Project[]; id?: string; brief?: boolean }) {
  const name = projects.find((p) => p.key === id)?.name ?? id;
  if (!name) return null;
  return (
    <span title={`Project ${name}`} className={cn("inline-flex h-4.5 max-w-full min-w-0 items-center gap-1 rounded-lg bg-foreground/6 pr-1.5 pl-0.5 text-[0.6875rem] font-medium text-muted-foreground", brief && "max-sm:shrink-0 max-sm:pr-0.5")}>
      <ProjectIcon name={name} className="size-3.5 rounded-md text-[0.5625rem]" />
      <span className={cn("truncate", brief && "max-sm:sr-only")}>{name}</span>
    </span>
  );
}

// Name is the project's, and changes in place.
function Name({ name, draft, setDraft, onRename }: { name: string; draft: string | null; setDraft: (draft: string | null) => void; onRename: (name: string) => Promise<void> }) {
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const end = () => (setDraft(null), setError(""));
  if (draft === null) {
    return (
      <button type="button" onClick={() => setDraft(name)} title="Rename the project" className="group -mx-1.5 flex min-w-0 items-center gap-2 rounded-lg px-1.5 text-left hover:bg-muted">
        <span className="truncate">{name}</span>
        <Pencil aria-hidden className="size-3.5 shrink-0 text-muted-foreground opacity-0 group-hover:opacity-100 group-focus-visible:opacity-100" />
      </button>
    );
  }
  const submit = async (e: FormEvent) => {
    e.preventDefault();
    if (draft.trim() === name) return end();
    setBusy(true);
    try {
      await onRename(draft.trim());
      end();
    } catch (err) {
      setError((err as Error).message);
    } finally {
      setBusy(false);
    }
  };
  return (
    <form onSubmit={(e) => void submit(e)} onKeyDown={(e) => e.key === "Escape" && end()} className="flex min-w-0 flex-1 flex-wrap items-center gap-2 text-sm font-normal tracking-normal">
      <Input aria-label="Project name" autoFocus required className="h-8 max-w-72 min-w-0 flex-1" value={draft} onChange={(e) => setDraft(e.target.value)} />
      <Button type="submit" size="sm" disabled={busy || !draft.trim()}>
        Save
      </Button>
      <Button type="button" size="sm" variant="ghost" onClick={end}>
        Cancel
      </Button>
      {error && (
        <p role="alert" className="w-full text-sm text-destructive first-letter:uppercase">
          {error}
        </p>
      )}
    </form>
  );
}

// ProjectHeader names the project and holds its views as tabs. The board and
// the list are two looks at one selection, so the filters stay between them.
export function ProjectHeader({ name, route, go, hosted, menu, onRename, onDelete }: { name: string; route: Route; go: Go; hosted: boolean; menu: RefObject<HTMLButtonElement | null>; onRename?: (name: string) => Promise<void>; onDelete: () => void }) {
  const [draft, setDraft] = useState<string | null>(null); // the name while it is being changed
  const begun = useRef(false); // from the menu, which must leave the focus to the field
  useEffect(() => setDraft(null), [route.project]);
  return (
    <header className="border-b px-4 pt-4 sm:px-6">
      <nav aria-label="Breadcrumb" className="text-xs text-muted-foreground">
        <Crumb {...routeLink(boardOf(route.project ? ALL : ""), go)}>Projects</Crumb>
        {onRename && (
          <>
            {" / "}
            <Crumb {...routeLink(boardOf(route.project), go)}>{route.project}</Crumb>
          </>
        )}
      </nav>
      <h1 className="mt-1 flex items-center gap-2 text-xl font-semibold tracking-tight">
        {isAll(route.project) ? <AllIcon /> : <ProjectIcon name={name} />}
        {onRename ? <Name key={route.project} name={name} draft={draft} setDraft={setDraft} onRename={onRename} /> : <span className="truncate">{name}</span>}
        {hosted && draft === null && (
          <DropdownMenu>
            <DropdownMenuTrigger asChild>
              <Button ref={menu} variant="ghost" size="icon-sm" aria-label="Project actions" title="Project actions">
                <Ellipsis />
              </Button>
            </DropdownMenuTrigger>
            <DropdownMenuContent className="min-w-44" onCloseAutoFocus={(e) => begun.current && ((begun.current = false), e.preventDefault())}>
              {onRename && (
                <DropdownMenuItem onSelect={() => ((begun.current = true), setDraft(name))}>
                  <Pencil /> Rename
                </DropdownMenuItem>
              )}
              <DropdownMenuItem onSelect={() => go(trashOf(route.project))}>
                <Trash2 /> Trash
              </DropdownMenuItem>
              {onRename && (
                <>
                  <DropdownMenuSeparator />
                  <DropdownMenuItem variant="destructive" onSelect={onDelete}>
                    <Trash2 /> Delete project
                  </DropdownMenuItem>
                </>
              )}
            </DropdownMenuContent>
          </DropdownMenu>
        )}
      </h1>
      <nav aria-label="Views" className="mt-2 -mb-px flex gap-1">
        {VIEWS.map(({ view, name, Icon }) => {
          const next: Route = { view, project: route.project, item: null, filters: view === "epics" ? NO_FILTERS : route.filters };
          const here = route.view === view;
          return (
            <a
              key={view}
              {...routeLink(next, go)}
              aria-current={here ? "page" : undefined}
              className={cn(
                "flex items-center gap-1.5 border-b-2 border-transparent px-2.5 py-2 text-sm font-medium text-muted-foreground outline-none hover:border-border hover:text-foreground focus-visible:bg-muted",
                here && "border-primary text-primary hover:border-primary hover:text-primary",
              )}
            >
              <Icon aria-hidden className="size-4" /> {name}
            </a>
          );
        })}
      </nav>
    </header>
  );
}
