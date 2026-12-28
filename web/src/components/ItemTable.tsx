import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import type { Project, Row } from "@/lib/api";
import { openFrom } from "@/lib/route";
import { cn } from "@/lib/utils";
import { EpicTag } from "@/lib/epics";
import { AssigneeAvatar } from "./Assignee";
import { ItemState, LabelTags, SizeBadge } from "./ItemBadges";
import { ProjectTag } from "./ProjectHeader";
import { StatusLozenge, TypeIcon } from "./StatusIcon";

// On a phone the table is the type, key, title and status; the rest is one
// tap away.
export function ItemTable({ rows, projects, onOpen }: { rows: Row[]; projects?: Project[]; onOpen: (id: string) => void }) {
  const people = rows.some((r) => r.assignee);
  const labels = projects || people ? "2xl:table-cell" : "lg:table-cell"; // the others take their room
  return (
    <div className="min-h-0 flex-1 overflow-auto rounded-2xl border bg-card">
      <Table>
        <TableHeader className="sticky top-0 z-10 bg-card [&_th]:text-xs [&_th]:font-medium [&_th]:text-muted-foreground">
          <TableRow className="hover:bg-transparent">
            <TableHead className="w-10 pl-4">Type</TableHead>
            <TableHead className="w-24 md:w-28">Key</TableHead>
            <TableHead>Summary</TableHead>
            <TableHead className="w-28">Status</TableHead>
            {projects && <TableHead className="hidden w-36 md:table-cell">Project</TableHead>}
            <TableHead className={cn("hidden md:table-cell", projects ? "w-40" : "w-52")}>Epic</TableHead>
            <TableHead className="hidden w-12 md:table-cell">Size</TableHead>
            {people && <TableHead className="hidden w-20 md:table-cell">Assignee</TableHead>}
            <TableHead className={cn("hidden w-48", labels)}>Labels</TableHead>
            <TableHead className="hidden w-24 pr-4 md:table-cell">
              <span className="sr-only">Can it start</span>
            </TableHead>
          </TableRow>
        </TableHeader>
        <TableBody>
          {rows.map((row) => (
            <TableRow
              key={row.id}
              tabIndex={0}
              className="cursor-pointer border-border/60 outline-none hover:bg-accent/50 focus-visible:bg-accent"
              onClick={(e) => openFrom(e, row.id, onOpen)}
              onKeyDown={(e) => {
                if (e.key === "Enter") onOpen(row.id);
              }}
            >
              <TableCell className="py-2 pl-4">
                <TypeIcon type={row.type} />
              </TableCell>
              <TableCell className={cn("text-muted-foreground", row.id.length > 10 && "max-md:whitespace-normal", row.status === "done" && "line-through")}>{row.id}</TableCell>
              <TableCell className="max-md:whitespace-normal md:max-w-0 md:truncate" title={row.title}>
                {row.title}
                {projects && (
                  <span className="mt-1 block max-w-24 md:hidden">
                    <ProjectTag projects={projects} id={row.project} />
                  </span>
                )}
              </TableCell>
              <TableCell>
                <StatusLozenge status={row.status} />
              </TableCell>
              {projects && (
                <TableCell className="hidden max-w-36 md:table-cell">
                  <ProjectTag projects={projects} id={row.project} />
                </TableCell>
              )}
              <TableCell className={cn("hidden md:table-cell", projects ? "max-w-40" : "max-w-52")}>{row.epic && <EpicTag id={row.epic} onOpen={onOpen} />}</TableCell>
              <TableCell className="hidden md:table-cell">{row.size && <SizeBadge size={row.size} />}</TableCell>
              {people && (
                <TableCell className="hidden md:table-cell">
                  <AssigneeAvatar row={row} />
                </TableCell>
              )}
              <TableCell className={cn("hidden", labels)}>
                <span className="flex max-w-48 items-center gap-1 overflow-hidden">
                  <LabelTags row={row} />
                </span>
              </TableCell>
              <TableCell className="hidden pr-4 md:table-cell">
                <ItemState row={row} />
              </TableCell>
            </TableRow>
          ))}
        </TableBody>
      </Table>
      {rows.length === 0 && <p className="px-4 py-12 text-center text-sm text-muted-foreground">Nothing matches these filters</p>}
    </div>
  );
}
