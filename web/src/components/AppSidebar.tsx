import type { MouseEvent } from "react";
import { Sidebar, SidebarContent, SidebarGroup, SidebarGroupContent, SidebarGroupLabel, SidebarMenu, SidebarMenuButton, SidebarMenuItem, useSidebar } from "@/components/ui/sidebar";
import type { Meta } from "@/lib/api";
import { EpicIcon } from "@/lib/epics";
import { NO_FILTERS, hrefOf, type Go, type Route } from "@/lib/route";
import type { Width } from "@/lib/prefs";
import { ProjectIcon } from "./ProjectHeader";
import { ResizeHandle } from "./ResizeHandle";

export function AppSidebar({ meta, route, go, width }: { meta: Meta | null; route: Route; go: Go; width: Width }) {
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
  const name = meta?.name || "taskroll";
  const epics = (meta?.epics ?? []).filter((e) => e.open > 0);
  return (
    <Sidebar className="md:top-13 md:h-[calc(100svh-(--spacing(13)))]">
      <SidebarContent className="gap-0 py-2">
        <SidebarGroup>
          <SidebarGroupLabel>Projects</SidebarGroupLabel>
          <SidebarGroupContent>
            <SidebarMenu>
              <SidebarMenuItem>
                <SidebarMenuButton asChild isActive={!route.filters.epic}>
                  <a {...link({ view: "board", item: null, filters: NO_FILTERS })}>
                    <ProjectIcon name={name} className="size-5.5 text-xs" />
                    <span>{name}</span>
                  </a>
                </SidebarMenuButton>
              </SidebarMenuItem>
            </SidebarMenu>
          </SidebarGroupContent>
        </SidebarGroup>
        {epics.length > 0 && (
          <SidebarGroup>
            <SidebarGroupLabel>Open epics</SidebarGroupLabel>
            <SidebarGroupContent>
              <nav aria-label="Open epics">
                <SidebarMenu>
                  {epics.map((e) => {
                    // From the list, stay in the list; from elsewhere, the board.
                    const next: Route = { view: route.view === "list" ? "list" : "board", item: null, filters: { ...NO_FILTERS, epic: e.id } };
                    const here = route.filters.epic === e.id;
                    return (
                      <SidebarMenuItem key={e.id}>
                        <SidebarMenuButton asChild isActive={here}>
                          <a {...link(next)} title={e.title} aria-current={here ? "true" : undefined}>
                            <EpicIcon id={e.id} className="size-5" />
                            <span className="min-w-0 flex-1 truncate">{e.title}</span>
                            <span className="text-xs text-muted-foreground tabular-nums" aria-label={`${e.open} open`}>
                              {e.open}
                            </span>
                          </a>
                        </SidebarMenuButton>
                      </SidebarMenuItem>
                    );
                  })}
                </SidebarMenu>
              </nav>
            </SidebarGroupContent>
          </SidebarGroup>
        )}
      </SidebarContent>
      <ResizeHandle label="Sidebar width" width={width} side="right" className="max-md:hidden" />
    </Sidebar>
  );
}
