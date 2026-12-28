import { Lock, Zap } from "lucide-react";
import { Badge } from "@/components/ui/badge";
import type { Row } from "@/lib/api";
import { cn } from "@/lib/utils";

// ItemState says whether open work can start. Most of it waits for something,
// so that is said quietly.
export function ItemState({ row }: { row: Row }) {
  if (row.status === "done" || row.status === "dropped") return null;
  const blockers = [...(row.blocked_by ?? []), ...(row.conditions ?? [])];
  if (blockers.length > 0) {
    return (
      <span className="inline-flex h-5 items-center gap-1 text-xs whitespace-nowrap text-muted-foreground" title={"Waits for " + blockers.join(", ")}>
        <Lock aria-hidden className="size-3" /> blocked
      </span>
    );
  }
  if (!row.ready) return null;
  return (
    <span className="inline-flex h-5 items-center gap-1 text-xs font-medium whitespace-nowrap text-emerald-700 dark:text-emerald-400">
      <Zap aria-hidden className="size-3" /> ready
    </span>
  );
}

const TAG = "block h-4.5 max-w-full min-w-0 truncate rounded-lg px-1.5 py-0 text-[0.6875rem] leading-4 font-normal";

export function ComponentTag({ row }: { row: Row }) {
  if (!row.component) return null;
  return (
    <Badge variant="secondary" title={`Component ${row.component}`} className={cn(TAG, "shrink")}>
      {row.component}
    </Badge>
  );
}

export function LabelTags({ row }: { row: Row }) {
  return (
    <>
      {row.blocker && (
        <Badge variant="destructive" className="h-4.5 rounded-lg px-1.5 text-[0.6875rem]">
          blocker
        </Badge>
      )}
      <ComponentTag row={row} />
      {(row.labels ?? []).map((l) => (
        <Badge key={l} variant="outline" title={l} className={TAG}>
          {l}
        </Badge>
      ))}
    </>
  );
}

export function SizeBadge({ size }: { size: string }) {
  return (
    <span title={`Size ${size}`} className="grid h-5 min-w-5 shrink-0 place-items-center rounded-full bg-muted px-1.5 text-[0.6875rem] font-semibold text-muted-foreground">
      {size}
    </span>
  );
}
