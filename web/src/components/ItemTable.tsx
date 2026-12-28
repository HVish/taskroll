import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { cn } from "@/lib/utils";
import type { Row } from "@/lib/api";
import { STATUS_DOT, STATUS_NAMES, shortEpic } from "@/lib/status";
import { ItemBadges } from "./ItemBadges";

// On a phone the table is the id, a dot for the status, and the title; the
// rest is one tap away.
export function ItemTable({ rows, onOpen }: { rows: Row[]; onOpen: (id: string) => void }) {
  return (
    <div className="min-h-0 flex-1 overflow-auto rounded-xl border">
      <Table>
        <TableHeader className="sticky top-0 bg-background">
          <TableRow>
            <TableHead className="w-20 md:w-28">ID</TableHead>
            <TableHead className="w-8 md:w-36">
              <span className="max-md:sr-only">Status</span>
            </TableHead>
            <TableHead>Title</TableHead>
            <TableHead className="hidden w-28 md:table-cell">Epic</TableHead>
            <TableHead className="hidden w-56 md:table-cell">Tags</TableHead>
          </TableRow>
        </TableHeader>
        <TableBody>
          {rows.map((row) => (
            <TableRow
              key={row.id}
              tabIndex={0}
              className="cursor-pointer"
              onClick={() => onOpen(row.id)}
              onKeyDown={(e) => {
                if (e.key === "Enter") onOpen(row.id);
              }}
            >
              <TableCell className="font-mono text-xs text-muted-foreground max-md:whitespace-normal">{row.id}</TableCell>
              <TableCell>
                <span className="inline-flex items-center gap-2 text-sm">
                  <span className={cn("size-2 rounded-full", STATUS_DOT[row.status])} />
                  <span className="max-md:sr-only">{STATUS_NAMES[row.status]}</span>
                </span>
              </TableCell>
              <TableCell className="max-md:whitespace-normal md:max-w-0 md:truncate" title={row.title}>
                {row.title}
              </TableCell>
              <TableCell className="hidden text-sm text-muted-foreground md:table-cell">{row.epic ? shortEpic(row.epic) : row.type}</TableCell>
              <TableCell className="hidden md:table-cell">
                <ItemBadges row={row} showEpic={false} />
              </TableCell>
            </TableRow>
          ))}
        </TableBody>
      </Table>
    </div>
  );
}
