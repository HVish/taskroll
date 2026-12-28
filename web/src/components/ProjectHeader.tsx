import type { MouseEvent } from "react";
import { Columns3, List, Zap } from "lucide-react";
import { NO_FILTERS, hrefOf, type Go, type Route } from "@/lib/route";
import { cn } from "@/lib/utils";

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

// ProjectHeader names the project and holds its views as tabs. The board and
// the list are two looks at one selection, so the filters stay between them.
export function ProjectHeader({ name, route, go }: { name: string; route: Route; go: Go }) {
  return (
    <header className="border-b px-4 pt-4 sm:px-6">
      <p className="text-xs text-muted-foreground">Projects</p>
      <h1 className="mt-1 flex items-center gap-2 text-xl font-semibold tracking-tight">
        <ProjectIcon name={name} />
        <span className="truncate">{name}</span>
      </h1>
      <nav aria-label="Views" className="mt-2 -mb-px flex gap-1">
        {VIEWS.map(({ view, name, Icon }) => {
          const next: Route = { view, item: null, filters: view === "epics" ? NO_FILTERS : route.filters };
          const here = route.view === view;
          return (
            <a
              key={view}
              href={hrefOf(next)}
              aria-current={here ? "page" : undefined}
              onClick={(e: MouseEvent) => {
                if (e.metaKey || e.ctrlKey || e.shiftKey) return;
                e.preventDefault();
                go(next);
              }}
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
