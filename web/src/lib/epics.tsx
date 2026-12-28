import { createContext, useContext, type ReactNode } from "react";
import { Zap } from "lucide-react";
import type { EpicSummary } from "@/lib/api";
import { itemLink } from "@/lib/route";
import { cn } from "@/lib/utils";

// An epic is shown by its title and a colour of its own. The colour comes
// from the epic's number, so it stays when other epics come and go.
const HUES = 12; // as many as index.css has

const epicHue = (id: string) => Number(/^(?:epic|[A-Z][A-Z0-9]+)-(\d+)/.exec(id)?.[1] ?? 0) % HUES;

const Titles = createContext<Map<string, string>>(new Map());

export function EpicTitles({ epics, children }: { epics: EpicSummary[] | null | undefined; children: ReactNode }) {
  return <Titles.Provider value={new Map((epics ?? []).map((e) => [e.id, e.title]))}>{children}</Titles.Provider>;
}

export const useEpicTitle = () => {
  const titles = useContext(Titles);
  return (id: string) => titles.get(id) ?? id;
};

export function EpicIcon({ id, className }: { id: string; className?: string }) {
  return (
    <span aria-hidden data-hue={epicHue(id)} className={cn("grid size-4.5 shrink-0 place-items-center rounded-lg bg-(--epic) text-white", className)}>
      <Zap className="size-3! fill-current" />
    </span>
  );
}

// EpicTag names an epic on something that belongs to it, and opens it. The
// keyboard gets there through the item, so a board is not twice as many stops.
export function EpicTag({ id, onOpen, className }: { id: string; onOpen: (id: string) => void; className?: string }) {
  const title = useEpicTitle()(id);
  return (
    <a
      {...itemLink(id, onOpen)}
      tabIndex={-1}
      draggable={false}
      title={`Epic: ${title}`}
      data-hue={epicHue(id)}
      className={cn(
        "inline-block max-w-full truncate rounded-lg bg-(--epic)/14 px-1.5 align-middle text-[0.6875rem] leading-4.5 font-semibold hover:underline text-[color-mix(in_oklch,var(--epic),var(--foreground)_35%)]",
        className,
      )}
    >
      {title}
    </a>
  );
}
