import { useEffect, useState } from "react";
import { Plus } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { api, type Meta, type Row } from "@/lib/api";
import { EpicIcon } from "@/lib/epics";
import { useProjectMeta } from "@/lib/meta";
import { cn } from "@/lib/utils";
import { AssigneePicker, PersonName, choosable } from "./Assignee";
import { MarkdownEditor } from "./MarkdownEditor";
import { EpicDialog, ProjectSelect, keepIf } from "./ProjectDialogs";

interface Props {
  open: boolean;
  meta: Meta;
  version: number; // moves on when the records may have changed
  defaultProject: string; // on a hosted server
  defaultEpic: string;
  defaultTitle?: string;
  onOpenChange: (open: boolean) => void;
  onCreated: (row: Row) => void;
  onEpicCreated: (epic: { id: string; title: string }) => void;
}

const NONE = "__none";

export function NewTaskDialog({ open, meta: page, version, defaultProject, defaultEpic, defaultTitle = "", onOpenChange, onCreated, onEpicCreated }: Props) {
  const [project, setProject] = useState(defaultProject);
  const own = useProjectMeta((open && project) || undefined, page, version);
  const meta = own ?? page;
  // Where ids are made of a project's key there is no prefix to choose, and
  // tasks can have a component.
  const keyed = meta.hosted || !!meta.project;
  const epics = own?.epics ?? [];
  const [epic, setEpic] = useState("");
  const [series, setSeries] = useState("");
  const [title, setTitle] = useState("");
  const [description, setDescription] = useState("");
  const [size, setSize] = useState(NONE);
  const [component, setComponent] = useState("");
  const [assignee, setAssignee] = useState("");
  const [depends, setDepends] = useState("");
  const [fields, setFields] = useState<Record<string, string>>({});
  const [markers, setMarkers] = useState<string[]>([]);
  const [blocker, setBlocker] = useState(false);
  const [bug, setBug] = useState(false);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const [newEpic, setNewEpic] = useState(false);

  const pickEpic = (id: string) => {
    setEpic(id);
    setSeries(meta.series[id]?.[0] ?? "");
  };

  useEffect(() => {
    if (!open) return;
    setProject(defaultProject);
    if (own && (!page.hosted || own.project === defaultProject)) pickEpic(epics.some((e) => e.id === defaultEpic) || !page.hosted ? defaultEpic || epics[0]?.id || "" : (epics[0]?.id ?? ""));
    else setEpic(""); // chosen once the project has loaded
    setComponent("");
    setAssignee("");
    setTitle(defaultTitle);
    setDescription("");
    setSize(NONE);
    setDepends("");
    setFields({});
    setMarkers([]);
    setBlocker(false);
    setBug(false);
    setError("");
  }, [open]);

  // Another project has its own epics, sizes and fields.
  useEffect(() => {
    if (!open || !page.hosted || !own || epics.some((e) => e.id === epic)) return;
    pickEpic((epics.find((e) => e.id === defaultEpic) ?? epics[0])?.id ?? "");
    setSize(NONE);
    setFields({});
    setMarkers([]);
  }, [open, own]);

  // A project can be closed to the one chosen in another.
  useEffect(() => {
    if (own && assignee && !choosable(own).some((p) => p.id === assignee)) setAssignee("");
  }, [own]);

  const submit = async (e: React.FormEvent) => {
    e.preventDefault();
    setBusy(true);
    setError("");
    try {
      const row = await api.addTask({
        project: project || undefined,
        epic,
        series: keyed ? undefined : series.trim(),
        component: component.trim() || undefined,
        assignee: assignee || undefined,
        title: title.trim(),
        description: description.trim() || undefined,
        size: size === NONE ? undefined : size,
        depends: depends
          .split(",")
          .map((s) => s.trim())
          .filter(Boolean),
        fields: Object.fromEntries(Object.entries(fields).filter(([, v]) => v.trim())),
        labels: markers,
        blocker,
        bug,
      });
      onCreated(row);
    } catch (err) {
      setError((err as Error).message);
    } finally {
      setBusy(false);
    }
  };

  const typed = [title, description, depends, component, ...Object.values(fields)].some((s) => s.trim() !== "");
  return (
    <>
      <Dialog open={open} onOpenChange={onOpenChange}>
        <DialogContent className="max-h-[92dvh] overflow-y-auto sm:max-w-2xl" {...keepIf(typed)}>
          <form onSubmit={submit} data-dirty={typed || undefined} className="flex min-w-0 flex-col gap-5">
            <DialogHeader>
              <DialogTitle>Create task</DialogTitle>
              <DialogDescription>{keyed ? "It gets the next number of its project." : "It gets the next free number after its ID prefix."}</DialogDescription>
            </DialogHeader>
            {page.hosted && (
              <div className="flex min-w-0 flex-col gap-1.5">
                <Label htmlFor="t-project">Project</Label>
                <ProjectSelect id="t-project" projects={page.projects ?? []} value={project} onChange={setProject} />
              </div>
            )}
            {!own ? (
              <p className="text-sm text-muted-foreground">Loading</p>
            ) : epics.length === 0 && !page.hosted ? (
              <p className="text-sm text-muted-foreground">
                There are no epics yet. Create one with <code className="font-mono">taskroll epic new</code>.
              </p>
            ) : (
              <>
                <div className={cn("grid gap-3", keyed ? "sm:grid-cols-[minmax(0,1fr)_12rem]" : "sm:grid-cols-[minmax(0,1fr)_8rem]")}>
                  <div className="flex min-w-0 flex-col gap-1.5">
                    <Label htmlFor="t-epic">Epic</Label>
                    {epics.length === 0 ? (
                      <Button id="t-epic" type="button" variant="outline" className="justify-start" onClick={() => setNewEpic(true)}>
                        <Plus data-icon="inline-start" /> Create the first epic
                      </Button>
                    ) : (
                      // The select reports "" when the epics it lists change.
                      <Select value={epic} onValueChange={(v) => v && pickEpic(v)}>
                        <SelectTrigger id="t-epic" className="w-full">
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
                    )}
                  </div>
                  {keyed ? (
                    <div className="flex min-w-0 flex-col gap-1.5">
                      <Label htmlFor="t-component">Component</Label>
                      <Input id="t-component" list="t-components" autoComplete="off" pattern="[a-z0-9]+(-[a-z0-9]+)*" title="Lower-case words joined by hyphens" placeholder="None" value={component} onChange={(e) => setComponent(e.target.value)} />
                      <datalist id="t-components">
                        {(meta.components ?? []).map((c) => (
                          <option key={c} value={c} />
                        ))}
                      </datalist>
                    </div>
                  ) : (
                    <div className="flex min-w-0 flex-col gap-1.5">
                      <Label htmlFor="t-series">ID prefix</Label>
                      <Input id="t-series" required pattern="[A-Za-z]+" autoComplete="off" placeholder="PAY" value={series} onChange={(e) => setSeries(e.target.value)} />
                    </div>
                  )}
                </div>
                <div className="flex min-w-0 flex-col gap-1.5">
                  <Label htmlFor="t-title">Title</Label>
                  <Input id="t-title" required autoFocus autoComplete="off" value={title} onChange={(e) => setTitle(e.target.value)} />
                </div>
                <div className="flex min-w-0 flex-col gap-1.5">
                  <Label>Description</Label>
                  {/* The key empties it, and takes it back to writing, each time it opens. */}
                  <MarkdownEditor key={String(open)} label="Description (markdown)" rows={6} dirty={description.trim() !== ""} value={description} onChange={setDescription} />
                </div>
                <div className={cn("grid gap-3", meta.hosted ? "sm:grid-cols-[7rem_12rem_minmax(0,1fr)]" : "sm:grid-cols-[8rem_minmax(0,1fr)]")}>
                  <div className="flex min-w-0 flex-col gap-1.5">
                    <Label htmlFor="t-size">Size</Label>
                    <Select value={size} onValueChange={setSize}>
                      <SelectTrigger id="t-size" className="w-full">
                        <SelectValue />
                      </SelectTrigger>
                      <SelectContent>
                        <SelectItem value={NONE}>None</SelectItem>
                        {(meta.sizes ?? []).map((s) => (
                          <SelectItem key={s} value={s}>
                            {s}
                          </SelectItem>
                        ))}
                      </SelectContent>
                    </Select>
                  </div>
                  {meta.hosted && (
                    <div className="flex min-w-0 flex-col gap-1.5">
                      <Label htmlFor="t-assignee">Assignee</Label>
                      <AssigneePicker meta={meta} value={assignee} onPick={setAssignee}>
                        <Button id="t-assignee" type="button" variant="outline" className="justify-start font-normal">
                          <PersonName person={choosable(meta).find((p) => p.id === assignee)} />
                        </Button>
                      </AssigneePicker>
                    </div>
                  )}
                  <div className="flex min-w-0 flex-col gap-1.5">
                    <Label htmlFor="t-depends">Depends on</Label>
                    <Input id="t-depends" autoComplete="off" placeholder={keyed ? `${meta.project ?? "SHOP"}-7, a human decision` : "PAY-001, a human decision"} value={depends} onChange={(e) => setDepends(e.target.value)} />
                  </div>
                </div>
                {(meta.fields ?? []).map((f) => (
                  <div key={f.key} className="flex flex-col gap-1.5">
                    <Label htmlFor={"t-f-" + f.key}>{f.label}</Label>
                    <Input
                      id={"t-f-" + f.key}
                      autoComplete="off"
                      pattern={f.pattern ? f.pattern.replace(/^\^|\$$/g, "") : undefined}
                      value={fields[f.key] ?? ""}
                      onChange={(e) => setFields({ ...fields, [f.key]: e.target.value })}
                    />
                  </div>
                ))}
                <div className="flex flex-wrap gap-x-5 gap-y-2">
                  <label htmlFor="t-bug" className="flex items-center gap-2 text-sm">
                    <Checkbox id="t-bug" checked={bug} onCheckedChange={(v) => setBug(v === true)} /> Bug
                  </label>
                  <label htmlFor="t-blocker" className="flex items-center gap-2 text-sm">
                    <Checkbox id="t-blocker" checked={blocker} onCheckedChange={(v) => setBlocker(v === true)} /> Blocker
                  </label>
                  {(meta.markers ?? []).map((m) => (
                    <label key={m.label} htmlFor={"t-m-" + m.label} className="flex items-center gap-2 text-sm">
                      <Checkbox
                        id={"t-m-" + m.label}
                        checked={markers.includes(m.label)}
                        onCheckedChange={(v) => setMarkers(v === true ? [...markers, m.label] : markers.filter((x) => x !== m.label))}
                      />
                      {m.marker}
                    </label>
                  ))}
                </div>
                {error && (
                  <p role="alert" className="text-sm text-destructive">
                    {error}
                  </p>
                )}
              </>
            )}
            <DialogFooter>
              <Button type="button" variant="ghost" onClick={() => onOpenChange(false)}>
                Cancel
              </Button>
              <Button type="submit" disabled={busy || epics.length === 0 || !epic}>
                Create
              </Button>
            </DialogFooter>
          </form>
        </DialogContent>
      </Dialog>
      {/* Beside the form, not in it: a form in a form would submit both. */}
      <EpicDialog
        open={newEpic}
        project={project}
        onOpenChange={setNewEpic}
        onSaved={(e) => {
          setNewEpic(false);
          setEpic(e.id);
          onEpicCreated(e);
        }}
      />
    </>
  );
}
