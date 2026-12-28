import type { MouseEvent } from "react";
import { LayoutGrid, Layers, List, ListChecks } from "lucide-react";
import {
  Sidebar,
  SidebarContent,
  SidebarFooter,
  SidebarGroup,
  SidebarGroupContent,
  SidebarHeader,
  SidebarMenu,
  SidebarMenuButton,
  SidebarMenuItem,
  useSidebar,
} from "@/components/ui/sidebar";
import type { Meta } from "@/lib/api";
import { NO_FILTERS, hrefOf, type Go, type Route } from "@/lib/route";
import { AccountMenu } from "./AccountMenu";

const VIEWS = [
  { view: "board", name: "Board", Icon: LayoutGrid },
  { view: "list", name: "List", Icon: List },
  { view: "epics", name: "Epics", Icon: Layers },
] as const;

export function AppSidebar({ meta, route, go, onError }: { meta: Meta | null; route: Route; go: Go; onError: (msg: string) => void }) {
  const { setOpenMobile } = useSidebar();
  return (
    <Sidebar collapsible="icon">
      <SidebarHeader>
        <div className="flex h-8 items-center gap-2 overflow-hidden px-2">
          <ListChecks aria-hidden className="size-4 shrink-0" />
          <span className="truncate text-sm font-semibold tracking-tight group-data-[collapsible=icon]:hidden">{meta?.name || "taskroll"}</span>
        </div>
      </SidebarHeader>
      <SidebarContent>
        <SidebarGroup>
          <SidebarGroupContent>
            <nav aria-label="Views">
              <SidebarMenu>
                {VIEWS.map(({ view, name, Icon }) => {
                  // The board and the list are two looks at one selection, so
                  // the filters stay when changing between them.
                  const next: Route = { view, item: null, filters: view === "epics" ? NO_FILTERS : route.filters };
                  const open = (e: MouseEvent) => {
                    if (e.metaKey || e.ctrlKey || e.shiftKey) return; // a new tab or window
                    e.preventDefault();
                    setOpenMobile(false);
                    go(next);
                  };
                  return (
                    <SidebarMenuItem key={view}>
                      <SidebarMenuButton asChild isActive={route.view === view} tooltip={name}>
                        <a href={hrefOf(next)} onClick={open} aria-current={route.view === view ? "page" : undefined}>
                          <Icon /> <span>{name}</span>
                        </a>
                      </SidebarMenuButton>
                    </SidebarMenuItem>
                  );
                })}
              </SidebarMenu>
            </nav>
          </SidebarGroupContent>
        </SidebarGroup>
      </SidebarContent>
      <SidebarFooter>
        {meta?.hosted ? (
          <AccountMenu actor={meta.actor} onError={onError} />
        ) : (
          meta && <p className="truncate px-3 py-1 text-xs text-muted-foreground group-data-[collapsible=icon]:hidden">as {meta.actor}</p>
        )}
      </SidebarFooter>
    </Sidebar>
  );
}
