import { useEffect, useState, type FormEvent } from "react";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { ApiError, api, type Meta, type Project, type Row } from "@/lib/api";
import { EpicIcon } from "@/lib/epics";
import { useProjectMeta } from "@/lib/meta";
import { Markdown } from "./Markdown";
import { MarkdownEditor } from "./MarkdownEditor";
import { ProjectIcon } from "./ProjectHeader";

// keepIf keeps a dialog open that holds what has been typed: neither a click
// outside nor Escape throws it away. Cancel and the cross do.
export const keepIf = (typed: boolean) => {
  const keep = (e: Event) => typed && e.preventDefault();
  return { onInteractOutside: keep, onEscapeKeyDown: keep };
};

function Problem({ error }: { error: string }) {
  if (!error) return null;
  return (
    <p role="alert" className="text-sm text-destructive first-letter:uppercase">
      {error}
    </p>
  );
}

const MAX_KEY = 10;

// suggestKey makes a key of a name: a single word itself, or the first letters
// of several, with a number when that is taken.
export function suggestKey(name: string, taken: string[]): string {
  const words = name
    .normalize("NFKD")
    .replace(/[\u0300-\u036f]/g, "")
    .toUpperCase()
    .split(/[^A-Z0-9]+/)
    .filter(Boolean);
  const joined = words.length > 1 ? words.map((w) => w[0]).join("") : (words[0] ?? "");
  const key = joined.replace(/^[0-9]+/, "").slice(0, MAX_KEY);
  if (key.length < 2) return "";
  for (let n = 1; ; n++) {
    const next = n === 1 ? key : key.slice(0, MAX_KEY - String(n).length) + n;
    if (!taken.includes(next) && next !== "ALL") return next;
  }
}

export function NewProjectDialog({ open, projects, onOpenChange, onCreated }: { open: boolean; projects: Project[]; onOpenChange: (open: boolean) => void; onCreated: (p: Project) => void }) {
  const [name, setName] = useState("");
  const [typed, setTyped] = useState<string | null>(null); // the key, once a person has changed it
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  useEffect(() => {
    if (!open) return;
    setName("");
    setTyped(null);
    setError("");
  }, [open]);
  const key =
    typed ??
    suggestKey(
      name,
      projects.map((p) => p.key),
    );

  const submit = async (e: FormEvent) => {
    e.preventDefault();
    setBusy(true);
    setError("");
    try {
      onCreated(await api.newProject({ key, name: name.trim() }));
    } catch (err) {
      setError((err as Error).message);
    } finally {
      setBusy(false);
    }
  };

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent {...keepIf(name.trim() !== "")}>
        <form onSubmit={(e) => void submit(e)} data-dirty={name.trim() !== "" || undefined} className="grid min-w-0 gap-5">
          <DialogHeader>
            <DialogTitle>Create project</DialogTitle>
            <DialogDescription>Tasks and epics are numbered by the key, as in {key || "SHOP"}-1.</DialogDescription>
          </DialogHeader>
          <div className="grid gap-1.5">
            <Label htmlFor="p-name">Name</Label>
            <Input id="p-name" required autoFocus autoComplete="off" value={name} onChange={(e) => setName(e.target.value)} />
          </div>
          <div className="grid gap-1.5">
            <Label htmlFor="p-key">Key</Label>
            <Input id="p-key" required autoComplete="off" maxLength={MAX_KEY} className="w-40" aria-describedby="p-key-help" value={key} onChange={(e) => setTyped(e.target.value.toUpperCase())} />
            <p id="p-key-help" className="text-xs text-muted-foreground">
              2 to 10 letters and digits. The key cannot be changed later; the name can.
            </p>
          </div>
          <Problem error={error} />
          <DialogFooter>
            <Button type="button" variant="ghost" onClick={() => onOpenChange(false)}>
              Cancel
            </Button>
            <Button type="submit" disabled={busy || !name.trim() || !key}>
              Create project
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}

// ProjectSelect picks one project.
export function ProjectSelect({ id, projects, value, onChange }: { id: string; projects: Project[]; value: string; onChange: (key: string) => void }) {
  return (
    <Select value={value} onValueChange={onChange}>
      <SelectTrigger id={id} className="w-full">
        <SelectValue placeholder="Choose a project" />
      </SelectTrigger>
      <SelectContent>
        {projects.map((p) => (
          <SelectItem key={p.key} value={p.key}>
            <ProjectIcon name={p.name} className="size-4.5 rounded-md text-[0.625rem]" /> <span className="truncate">{p.name}</span>
          </SelectItem>
        ))}
      </SelectContent>
    </Select>
  );
}

interface EpicDialogProps {
  open: boolean;
  epic?: { id: string; title: string; intro?: string }; // to change; without one, a new epic
  project?: string; // of a new epic
  projects?: Project[]; // to choose from, where the page is of several
  onOpenChange: (open: boolean) => void;
  onSaved: (epic: { id: string; title: string }) => void;
}

// EpicDialog creates an epic, or changes one's title and description.
export function EpicDialog({ open, epic, project = "", projects, onOpenChange, onSaved }: EpicDialogProps) {
  const [key, setKey] = useState(project);
  const [from, setFrom] = useState({ title: "", intro: "" });
  const [title, setTitle] = useState("");
  const [intro, setIntro] = useState("");
  const [stale, setStale] = useState(false); // from is what somebody else saved meanwhile
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const read = (e?: { title: string; intro?: string }) => ({ title: e?.title ?? "", intro: e?.intro ?? "" });
  useEffect(() => {
    if (!open) return;
    const was = read(epic);
    setKey(project);
    setFrom(was);
    setTitle(was.title);
    setIntro(was.intro.trim());
    setStale(false);
    setError("");
  }, [open]);
  const newTitle = title.trim() !== from.title;
  const newIntro = intro.trim() !== from.intro.trim();
  const dirty = newTitle || newIntro;

  const submit = async (e?: FormEvent) => {
    e?.preventDefault();
    if (busy || !title.trim()) return;
    if (epic && !dirty) return onOpenChange(false);
    setBusy(true);
    setError("");
    try {
      onSaved(
        epic
          ? await api.edit(epic.id, { title: newTitle ? { from: from.title, to: title.trim() } : undefined, intro: newIntro ? { from: from.intro, to: intro.trim() } : undefined })
          : await api.newEpic({ project: key, title: title.trim(), intro: intro.trim() || undefined }),
      );
    } catch (err) {
      setError((err as Error).message);
      if (err instanceof ApiError && err.item) {
        const now = read(err.item);
        // What this person left alone goes on from what it reads now.
        if (!newTitle) setTitle(now.title);
        if (!newIntro) setIntro(now.intro.trim());
        setFrom(now);
        setStale(true);
      }
    } finally {
      setBusy(false);
    }
  };

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="max-h-[92dvh] overflow-y-auto sm:max-w-2xl" {...keepIf(dirty)}>
        <form onSubmit={(e) => void submit(e)} data-dirty={dirty || undefined} className="grid min-w-0 grid-cols-1 gap-5">
          <DialogHeader>
            <DialogTitle>{epic ? `Edit ${epic.id}` : "Create epic"}</DialogTitle>
            <DialogDescription>{epic ? "Its title and description." : "A piece of work that tasks belong to. It gets the next number of its project."}</DialogDescription>
          </DialogHeader>
          {!epic && projects && (
            <div className="grid min-w-0 gap-1.5">
              <Label htmlFor="e-project">Project</Label>
              <ProjectSelect id="e-project" projects={projects} value={key} onChange={setKey} />
            </div>
          )}
          <div className="grid min-w-0 gap-1.5">
            <Label htmlFor="e-title">Title</Label>
            <Input id="e-title" required autoFocus autoComplete="off" value={title} onChange={(e) => setTitle(e.target.value)} />
          </div>
          <div className="grid min-w-0 grid-cols-1 gap-1.5">
            <Label>Description</Label>
            <MarkdownEditor label="Epic description (markdown)" rows={6} dirty={newIntro} value={intro} onChange={setIntro} onSubmit={() => void submit()} />
          </div>
          <Problem error={error} />
          {stale && (
            <div className="grid gap-2 rounded-lg border border-amber-500/50 p-3 text-sm">
              <p className="text-xs text-amber-700 dark:text-amber-400">Yours is kept above. Saving again replaces what it now reads:</p>
              <div className="grid max-h-60 gap-1 overflow-y-auto">
                <p className="font-medium">{from.title}</p>
                <Markdown text={from.intro} />
              </div>
            </div>
          )}
          <DialogFooter>
            <Button type="button" variant="ghost" onClick={() => onOpenChange(false)}>
              Cancel
            </Button>
            <Button type="submit" disabled={busy || !title.trim()}>
              {epic ? "Save" : "Create epic"}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}

// MoveDialog takes a task to an epic of another project.
export function MoveDialog({ open, row, meta, onOpenChange, onMoved }: { open: boolean; row: Row; meta: Meta; onOpenChange: (open: boolean) => void; onMoved: (row: Row) => void }) {
  const others = (meta.projects ?? []).filter((p) => p.key !== row.project);
  const [key, setKey] = useState("");
  const [epic, setEpic] = useState("");
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const [creating, setCreating] = useState(false);
  const [version, setVersion] = useState(0); // counts the epics created here
  const there = useProjectMeta(open ? key || undefined : undefined, null, version);
  const epics = there?.epics ?? [];
  useEffect(() => {
    if (!open) return;
    setKey(others.length === 1 ? others[0].key : "");
    setEpic("");
    setError("");
  }, [open]);

  const submit = async (e: FormEvent) => {
    e.preventDefault();
    setBusy(true);
    setError("");
    try {
      const moved = await api.edit(row.id, { project: { from: row.project ?? "", to: key }, epic: { from: row.epic, to: epic } });
      onOpenChange(false);
      onMoved(moved);
    } catch (err) {
      setError((err as Error).message);
    } finally {
      setBusy(false);
    }
  };

  return (
    <>
      <Dialog open={open} onOpenChange={onOpenChange}>
        <DialogContent>
          <form onSubmit={(e) => void submit(e)} className="grid min-w-0 gap-5">
            <DialogHeader>
              <DialogTitle>Move {row.id} to another project</DialogTitle>
              <DialogDescription>It gets a new id there. {row.id} keeps leading to it.</DialogDescription>
            </DialogHeader>
            <div className="grid min-w-0 gap-1.5">
              <Label htmlFor="m-project">Project</Label>
              <ProjectSelect id="m-project" projects={others} value={key} onChange={(k) => (setKey(k), setEpic(""), setError(""))} />
            </div>
            {there && epics.length === 0 ? (
              <div className="grid justify-items-start gap-2">
                <p className="text-sm text-muted-foreground">{there.name} has no epics yet.</p>
                <Button type="button" variant="outline" onClick={() => setCreating(true)}>
                  Create epic
                </Button>
              </div>
            ) : (
              <div className="grid min-w-0 gap-1.5">
                <Label htmlFor="m-epic">Epic</Label>
                <Select value={epic} onValueChange={(v) => v && setEpic(v)} disabled={!there}>
                  <SelectTrigger id="m-epic" className="w-full">
                    <SelectValue placeholder="Choose an epic" />
                  </SelectTrigger>
                  <SelectContent>
                    {epics.map((e) => (
                      <SelectItem key={e.id} value={e.id}>
                        <EpicIcon id={e.id} /> <span className="truncate">{e.title}</span>
                      </SelectItem>
                    ))}
                  </SelectContent>
                </Select>
              </div>
            )}
            <Problem error={error} />
            <DialogFooter>
              <Button type="button" variant="ghost" onClick={() => onOpenChange(false)}>
                Cancel
              </Button>
              <Button type="submit" disabled={busy || !key || !epic}>
                Move
              </Button>
            </DialogFooter>
          </form>
        </DialogContent>
      </Dialog>
      <EpicDialog
        open={creating}
        project={key}
        onOpenChange={setCreating}
        onSaved={(e) => {
          setCreating(false);
          setEpic(e.id);
          setVersion(version + 1);
        }}
      />
    </>
  );
}
