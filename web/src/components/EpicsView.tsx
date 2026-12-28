import { useEffect, useState } from "react";
import { Progress } from "@/components/ui/progress";
import { Skeleton } from "@/components/ui/skeleton";
import { api, type Epic } from "@/lib/api";
import { NO_FILTERS, hrefOf, type Go, type Route } from "@/lib/route";
import { Markdown } from "./Markdown";

export function EpicsView({ version, go, onError }: { version: number; go: Go; onError: (msg: string) => void }) {
  const [epics, setEpics] = useState<Epic[] | null>(null);
  useEffect(() => {
    let live = true;
    api
      .epics()
      .then((e) => live && setEpics(e))
      .catch((e: Error) => live && onError(e.message));
    return () => {
      live = false;
    };
  }, [version, onError]);

  if (!epics) return <Skeleton className="h-40 rounded-xl" />;
  if (epics.length === 0) {
    return (
      <p className="text-sm text-muted-foreground">
        There are no epics yet. Create one with <code className="font-mono">taskroll epic new</code>.
      </p>
    );
  }
  return (
    <ul className="grid min-h-0 w-full flex-1 content-start gap-3 overflow-y-auto pb-4">
      {epics.map((e) => {
        const total = e.done + e.open;
        const percent = total ? Math.round((e.done / total) * 100) : 0;
        const board: Route = { view: "board", item: null, filters: { ...NO_FILTERS, epic: e.id, all: true } };
        return (
          <li key={e.id} className="mx-auto grid w-full grid-cols-1 max-w-4xl gap-2 rounded-xl border bg-card p-4">
            <div className="flex flex-wrap items-baseline gap-x-3">
              <h2 className="font-medium">
                <a
                  href={hrefOf(board)}
                  className="underline-offset-4 hover:underline"
                  onClick={(ev) => {
                    if (ev.metaKey || ev.ctrlKey || ev.shiftKey) return;
                    ev.preventDefault();
                    go(board);
                  }}
                >
                  {e.title}
                </a>
              </h2>
              <span className="font-mono text-xs text-muted-foreground">{e.id}</span>
            </div>
            <div className="flex items-center gap-3">
              <Progress value={percent} aria-label={`${e.title}: ${e.done} of ${total} done`} />
              <span className="w-10 text-right text-xs text-muted-foreground tabular-nums">{percent}%</span>
            </div>
            <p className="text-xs text-muted-foreground tabular-nums">
              {total === 0 ? "No tasks yet" : `${e.done} of ${total} done · ${e.ready} ready · ${e.blocked} blocked`}
            </p>
            {e.intro?.trim() && <Markdown text={e.intro} className="text-muted-foreground" />}
          </li>
        );
      })}
    </ul>
  );
}
