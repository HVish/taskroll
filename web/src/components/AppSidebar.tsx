import type { MouseEvent, ReactNode } from "react";
import { ListFilter, Plus, Trash2 } from "lucide-react";
import { Sidebar, SidebarContent, SidebarGroup, SidebarGroupAction, SidebarGroupContent, SidebarGroupLabel, SidebarMenu, SidebarMenuAction, SidebarMenuButton, SidebarMenuItem, useSidebar } from "@/components/ui/sidebar";
import { ALL, type Meta, type Project } from "@/lib/api";
import { EpicIcon } from "@/lib/epics";
import { NO_FILTERS, isAll, hrefOf, itemLink, trashOf, type Go, type Route } from "@/lib/route";
import type { Width } from "@/lib/prefs";
import { cn } from "@/lib/utils";
import { AllIcon, ProjectIcon } from "./ProjectHeader";
import { ResizeHandle } from "./ResizeHandle";

interface Props {
  meta: Meta | null;
  hosted: boolean;
  projects: Project[];
  current: string; // the project shown, also behind an item's own page
  route: Route;
  go: Go;
  width: Width;
  onNewProject: () => void;
  onNewEpic: () => void;
  onOpen: (id: string) => void;
}

export function AppSidebar({ meta, hosted, projects, current, route, go, width, onNewProject, onNewEpic, onOpen }: Props) {
  const { setOpenMobile } = useSidebar();
  const link = (next: Route) => ({
    href: hrefOf(next),
    onClick: (e: MouseEvent) => {
      if (e.metaKey || e.ctrlKey || e.shiftKey) return; // a new tab or window
      e.preventDefault();
      setOpenMobile(false);
      go(next);
    },
  });
  const epics = (meta?.epics ?? []).filter((e) => e.open > 0 || (hosted && e.done === 0)); // a new one has no tasks yet
  const view = route.view === "item" ? "board" : route.view; // switching keeps the view
  const project = (key: string, name: string, icon: ReactNode) => (
    <SidebarMenuItem key={key}>
      <SidebarMenuButton asChild isActive={current === key && !route.filters.epic}>
        <a {...link({ view: hosted ? view : "board", project: key, item: null, filters: NO_FILTERS })} aria-current={current === key ? "true" : undefined}>
          {icon}
          <span className="truncate">{name}</span>
        </a>
      </SidebarMenuButton>
    </SidebarMenuItem>
  );
  return (
    <Sidebar className="md:top-13 md:h-[calc(100svh-(--spacing(13)))]">
      <SidebarContent className="gap-0 py-2">
        <SidebarGroup>
          <SidebarGroupLabel>Projects</SidebarGroupLabel>
          {hosted && (
            <SidebarGroupAction
              aria-label="Create project"
              title="Create project"
              onClick={() => {
                setOpenMobile(false);
                onNewProject();
              }}
            >
              <Plus />
            </SidebarGroupAction>
          )}
          <SidebarGroupContent>
            <nav aria-label="Projects">
              <SidebarMenu>
                {hosted ? (
                  <>
                    {projects.length > 0 && project(ALL, "All projects", <AllIcon className="size-5.5" />)}
                    {projects.map((p) => project(p.key, p.name, <ProjectIcon name={p.name} className="size-5.5 text-xs" />))}
                  </>
                ) : (
                  project("", meta?.name || "taskroll", <ProjectIcon name={meta?.name || "taskroll"} className="size-5.5 text-xs" />)
                )}
              </SidebarMenu>
            </nav>
          </SidebarGroupContent>
        </SidebarGroup>
        {(epics.length > 0 || (hosted && meta && projects.length > 0)) && (
          <SidebarGroup>
            <SidebarGroupLabel>Open epics</SidebarGroupLabel>
            {hosted && (
              <SidebarGroupAction
                aria-label="Create epic"
                title="Create epic"
                onClick={() => {
                  setOpenMobile(false);
                  onNewEpic();
                }}
              >
                <Plus />
              </SidebarGroupAction>
            )}
            <SidebarGroupContent>
              <nav aria-label="Open epics">
                <SidebarMenu>
                  {epics.map((e) => {
                    // The name opens the epic; the button beside it shows only its
                    // items, or all again. From the list, that stays in the list.
                    const only = route.filters.epic === e.id;
                    const next: Route = { view: route.view === "list" ? "list" : "board", project: current, item: null, filters: only ? NO_FILTERS : { ...NO_FILTERS, epic: e.id } };
                    const here = only || route.item === e.id;
                    const label = only ? "Show the items of every epic" : `Show only the items of ${e.title}`;
                    return (
                      <SidebarMenuItem key={e.id}>
                        {/* On a wide page the button takes the count's place. */}
                        <SidebarMenuButton asChild isActive={here} className="md:group-has-data-[sidebar=menu-action]/menu-item:pr-2.5">
                          <a
                            {...itemLink(e.id, (id) => {
                              setOpenMobile(false);
                              onOpen(id);
                            })}
                            title={e.title}
                            aria-current={here ? "true" : undefined}
                            className="max-md:pr-9"
                          >
                            <EpicIcon id={e.id} className="size-5" />
                            <span className="min-w-0 flex-1 truncate">{e.title}</span>
                            {hosted && isAll(current) && <span className="text-xs text-muted-foreground">{e.project}</span>}
                            <span className={cn("text-xs text-muted-foreground tabular-nums md:group-focus-within/menu-item:opacity-0 md:group-hover/menu-item:opacity-0", only && "md:opacity-0")} aria-label={`${e.open} open`}>
                              {e.open}
                            </span>
                          </a>
                        </SidebarMenuButton>
                        <SidebarMenuAction asChild showOnHover className={cn("top-2 right-2", only && "text-primary md:opacity-100")}>
                          <a {...link(next)} title={label} aria-label={label}>
                            <ListFilter />
                          </a>
                        </SidebarMenuAction>
                      </SidebarMenuItem>
                    );
                  })}
                </SidebarMenu>
              </nav>
            </SidebarGroupContent>
          </SidebarGroup>
        )}
        {hosted && projects.length > 0 && current && (
          <SidebarGroup className="mt-auto">
            <SidebarMenu>
              <SidebarMenuItem>
                <SidebarMenuButton asChild isActive={route.view === "trash"}>
                  <a {...link(trashOf(current))} aria-current={route.view === "trash" ? "page" : undefined}>
                    <Trash2 aria-hidden className="mx-0.5" />
                    <span>Trash</span>
                  </a>
                </SidebarMenuButton>
              </SidebarMenuItem>
            </SidebarMenu>
          </SidebarGroup>
        )}
      </SidebarContent>
      <ResizeHandle label="Sidebar width" width={width} side="right" className="max-md:hidden" />
    </Sidebar>
  );
}
