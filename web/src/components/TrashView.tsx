import { useEffect, useState } from "react";
import { Trash2, Undo2 } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Skeleton } from "@/components/ui/skeleton";
import { api, type Deleted, type Project } from "@/lib/api";
import { EpicIcon } from "@/lib/epics";
import { counted } from "@/lib/utils";
import { ProjectTag } from "./ProjectHeader";
import { TypeIcon } from "./StatusIcon";

const when = (at: string) => new Date(at).toLocaleString(undefined, { dateStyle: "medium", timeStyle: "short" });

// TrashView is what has been deleted, the latest first.
export function TrashView({ project, projects, version, onRestore }: { project: string; projects?: Project[]; version: number; onRestore: (id: string) => Promise<void> }) {
  const [all, setAll] = useState<Deleted[] | null>(null);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState("");
  useEffect(() => {
    let live = true;
    api
      .trash(project)
      .then((t) => live && (setAll(t), setError("")))
      .catch((e: Error) => live && setError(e.message));
    return () => {
      live = false;
    };
  }, [project, version]);

  if (error) return <p className="m-auto max-w-md text-center text-sm text-muted-foreground first-letter:uppercase">{error}</p>;
  if (!all) return <Skeleton className="h-64 rounded-2xl" />;
  if (all.length === 0) {
    return (
      <div className="m-auto grid justify-items-center gap-2 text-center">
        <Trash2 aria-hidden className="size-8 text-muted-foreground/50" />
        <h2 className="font-semibold">The trash is empty</h2>
        <p className="max-w-sm text-sm text-muted-foreground">Epics and tasks that are deleted come here, and can be restored.</p>
      </div>
    );
  }
  const restore = async (id: string) => {
    setBusy(id);
    await onRestore(id);
    setBusy("");
  };
  return (
    <div className="grid min-h-0 flex-1 content-start gap-3 overflow-y-auto">
      <h2 className="flex items-baseline justify-between font-semibold">
        Trash <span className="text-xs font-normal text-muted-foreground tabular-nums">{all.length}</span>
      </h2>
      <ul aria-label="Trash" className="rounded-2xl border bg-card">
        {all.map((d) => (
          <li key={d.id} className="flex items-center gap-3 border-b px-4 py-3 last:border-b-0">
            {d.type === "epic" ? <EpicIcon id={d.id} /> : <TypeIcon type={d.type} />}
            <div className="grid min-w-0 flex-1 gap-0.5">
              <div className="flex min-w-0 items-center gap-2 text-sm">
                <span className="shrink-0 text-xs font-medium text-muted-foreground">{d.id}</span>
                <span className="truncate font-medium" title={d.title}>
                  {d.title}
                </span>
                {projects && <ProjectTag brief projects={projects} id={d.project} />}
              </div>
              <p className="text-xs text-muted-foreground">
                {d.type === "epic" && d.tasks ? `With ${counted(d.tasks, "task")}. ` : ""}
                Deleted {when(d.at)} by {d.by}
                {d.held && `. Its epic ${d.epic} is in the trash too; restore that first`}
              </p>
            </div>
            <Button variant="outline" size="sm" disabled={d.held || busy !== ""} aria-label={`Restore ${d.id}`} onClick={() => void restore(d.id)}>
              <Undo2 data-icon="inline-start" /> Restore
            </Button>
          </li>
        ))}
      </ul>
    </div>
  );
}
