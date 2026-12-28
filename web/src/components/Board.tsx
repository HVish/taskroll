import { useState } from "react";
import { Check, Plus } from "lucide-react";
import { cn } from "@/lib/utils";
import type { Project, Row, Status } from "@/lib/api";
import { EpicTag } from "@/lib/epics";
import { openFrom } from "@/lib/route";
import { BOARD_STATUSES, RECENT_DONE_DAYS, STATUS_NAMES } from "@/lib/status";
import { AssigneeAvatar, personText } from "./Assignee";
import { ItemState, LabelTags, SizeBadge } from "./ItemBadges";
import { ProjectTag } from "./ProjectHeader";
import { TypeIcon } from "./StatusIcon";

interface Props {
  rows: Row[];
  projects?: Project[]; // given when the cards are of several
  only: Status | ""; // the status filtered on, which leaves one column
  showDone: boolean;
  hiddenDone: number; // done items older than the recent window, left out
  onShowAllDone: () => void;
  onOpen: (id: string) => void;
  onCreate: () => void;
  onMove: (row: Row, status: Status) => void;
}

export function Board({ rows, projects, only, showDone, hiddenDone, onShowAllDone, onOpen, onCreate, onMove }: Props) {
  const [over, setOver] = useState<Status | null>(null);
  const statuses = only ? [only] : BOARD_STATUSES;
  return (
    <div className="grid min-h-0 flex-1 auto-cols-[minmax(14.5rem,1fr)] grid-flow-col gap-3 overflow-x-auto pb-2">
      {statuses.map((status) => {
        const items = rows.filter((r) => r.status === status);
        return (
          <section
            key={status}
            aria-label={STATUS_NAMES[status]}
            className={cn("flex min-h-0 max-w-md flex-col rounded-2xl bg-muted/80 ring-1 ring-transparent transition dark:bg-sidebar", over === status && "bg-primary/8 ring-primary/50")}
            onDragOver={(e) => {
              e.preventDefault();
              setOver(status);
            }}
            onDragLeave={() => setOver((s) => (s === status ? null : s))}
            onDrop={(e) => {
              e.preventDefault();
              setOver(null);
              const id = e.dataTransfer.getData("text/plain");
              const row = rows.find((r) => r.id === id);
              if (row && row.status !== status) onMove(row, status);
            }}
          >
            <header className="flex items-center gap-2 px-3 pt-3 pb-2 text-xs font-semibold tracking-wide text-muted-foreground uppercase">
              {STATUS_NAMES[status]}
              <span className="tabular-nums">{items.length}</span>
              {status === "done" && <Check aria-hidden className="size-4 text-emerald-600 dark:text-emerald-400" />}
            </header>
            <div className="flex min-h-24 flex-col gap-1.5 overflow-y-auto px-1.5 pt-0.5 pb-1.5">
              {items.map((row) => (
                <article
                  key={row.id}
                  role="button"
                  aria-label={`${row.id}: ${row.title}` + (row.assignee ? `, assigned to ${personText(row.assignee)}` : "")}
                  tabIndex={0}
                  draggable
                  onDragStart={(e) => e.dataTransfer.setData("text/plain", row.id)}
                  onClick={(e) => openFrom(e, row.id, onOpen)}
                  onKeyDown={(e) => {
                    if (e.key === "Enter" || e.key === " ") {
                      e.preventDefault();
                      onOpen(row.id);
                    }
                  }}
                  className="cursor-pointer rounded-xl bg-card p-3 text-card-foreground shadow-[0_1px_1px_rgb(0_0_0/0.12),0_0_1px_rgb(0_0_0/0.3)] transition-colors hover:bg-accent focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
                >
                  <div className="text-sm leading-snug text-pretty">{row.title}</div>
                  <div className="mt-2 flex flex-wrap items-center gap-1 empty:hidden">
                    {projects && <ProjectTag projects={projects} id={row.project} />}
                    {row.epic && <EpicTag id={row.epic} onOpen={onOpen} />}
                    <LabelTags row={row} />
                  </div>
                  <div className="mt-2.5 flex flex-wrap items-center gap-1.5 text-xs">
                    <TypeIcon type={row.type} />
                    <span className={cn("font-medium whitespace-nowrap text-muted-foreground", status === "done" && "line-through")}>{row.id}</span>
                    <span className="ml-auto flex items-center gap-1.5">
                      <ItemState row={row} />
                      {row.size && <SizeBadge size={row.size} />}
                      <AssigneeAvatar row={row} />
                    </span>
                  </div>
                </article>
              ))}
              {items.length === 0 && (
                <p className="rounded-lg border border-dashed px-3 py-6 text-center text-xs text-muted-foreground">
                  {status === "done" && !showDone ? `Nothing done in the last ${RECENT_DONE_DAYS} days` : "Drop a card here"}
                </p>
              )}
              {status === "todo" && (
                <button
                  type="button"
                  onClick={onCreate}
                  className="flex items-center gap-1.5 rounded-xl px-2 py-1.5 text-left text-sm font-medium text-muted-foreground hover:bg-foreground/6 hover:text-foreground"
                >
                  <Plus aria-hidden className="size-4" /> Create
                </button>
              )}
              {status === "done" && !showDone && hiddenDone > 0 && (
                <button type="button" onClick={onShowAllDone} className="rounded-lg px-3 py-2 text-xs text-muted-foreground underline-offset-4 hover:text-foreground hover:underline">
                  Showing the last {RECENT_DONE_DAYS} days · show {hiddenDone} older
                </button>
              )}
            </div>
          </section>
        );
      })}
    </div>
  );
}
