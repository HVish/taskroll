import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import type { Row } from "@/lib/api";
import { openFrom } from "@/lib/route";
import { cn } from "@/lib/utils";
import { EpicTag } from "@/lib/epics";
import { ItemState, LabelTags, SizeBadge } from "./ItemBadges";
import { StatusLozenge, TypeIcon } from "./StatusIcon";

// On a phone the table is the type, key, title and status; the rest is one
// tap away.
export function ItemTable({ rows, onOpen }: { rows: Row[]; onOpen: (id: string) => void }) {
  return (
    <div className="min-h-0 flex-1 overflow-auto rounded-2xl border bg-card">
      <Table>
        <TableHeader className="sticky top-0 z-10 bg-card [&_th]:text-xs [&_th]:font-medium [&_th]:text-muted-foreground">
          <TableRow className="hover:bg-transparent">
            <TableHead className="w-10 pl-4">Type</TableHead>
            <TableHead className="w-20 md:w-24">Key</TableHead>
            <TableHead>Summary</TableHead>
            <TableHead className="w-28">Status</TableHead>
            <TableHead className="hidden w-52 md:table-cell">Epic</TableHead>
            <TableHead className="hidden w-12 md:table-cell">Size</TableHead>
            <TableHead className="hidden w-48 lg:table-cell">Labels</TableHead>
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
              <TableCell className={cn("text-muted-foreground max-md:whitespace-normal", row.status === "done" && "line-through")}>{row.id}</TableCell>
              <TableCell className="max-md:whitespace-normal md:max-w-0 md:truncate" title={row.title}>
                {row.title}
              </TableCell>
              <TableCell>
                <StatusLozenge status={row.status} />
              </TableCell>
              <TableCell className="hidden max-w-52 md:table-cell">{row.epic && <EpicTag id={row.epic} />}</TableCell>
              <TableCell className="hidden md:table-cell">{row.size && <SizeBadge size={row.size} />}</TableCell>
              <TableCell className="hidden lg:table-cell">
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
