import { Bug, Check, Lightbulb, Zap, type LucideIcon } from "lucide-react";
import type { Status } from "@/lib/api";
import { STATUS_NAMES } from "@/lib/status";
import { cn } from "@/lib/utils";

const COLORS: Record<Status, string> = {
  todo: "bg-foreground/10 text-foreground/75",
  in_progress: "bg-sky-500/18 text-sky-800 dark:text-sky-300",
  in_review: "bg-violet-500/18 text-violet-800 dark:text-violet-300",
  done: "bg-emerald-500/20 text-emerald-800 dark:text-emerald-300",
  dropped: "bg-foreground/6 text-muted-foreground line-through",
};

export function StatusLozenge({ status, className }: { status: Status; className?: string }) {
  return (
    <span className={cn("inline-flex h-4.5 shrink-0 items-center rounded-lg px-1.5 text-[0.6875rem] font-bold tracking-wide whitespace-nowrap uppercase", COLORS[status], className)}>
      {STATUS_NAMES[status]}
    </span>
  );
}

const TYPES: Record<string, [LucideIcon, string]> = {
  task: [Check, "bg-sky-600"],
  bug: [Bug, "bg-red-600"],
  epic: [Zap, "bg-violet-600"],
};

export function TypeIcon({ type, className }: { type: string; className?: string }) {
  const [Icon, color] = TYPES[type] ?? [Lightbulb, "bg-amber-600"];
  return (
    <span role="img" aria-label={type} title={type} className={cn("grid size-4.5 shrink-0 place-items-center rounded-lg text-white", color, className)}>
      <Icon strokeWidth={3} className="size-3!" />
    </span>
  );
}
