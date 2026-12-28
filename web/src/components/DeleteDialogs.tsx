import { useEffect, useState, type FormEvent, type RefObject } from "react";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { api, type Deleted, type Holds, type Row } from "@/lib/api";
import { counted } from "@/lib/utils";
import { Problem } from "./ProjectDialogs";

type Menu = RefObject<HTMLButtonElement | null>;

// The item of the menu that opened a dialog is gone when it closes, so the
// focus goes back to the menu's button.
const backTo = (menu: Menu) => ({
  onCloseAutoFocus: (e: Event) => {
    e.preventDefault();
    menu.current?.focus();
  },
});

// DeleteItemDialog asks before an item goes to the trash, and says how many
// tasks go with an epic.
export function DeleteItemDialog({ open, row, menu, onOpenChange, onDeleted }: { open: boolean; row: Row; menu: Menu; onOpenChange: (open: boolean) => void; onDeleted: (gone: Deleted) => void }) {
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  useEffect(() => setError(""), [open]);
  const epic = row.type === "epic";
  const tasks = row.children?.length ?? 0;
  const remove = async () => {
    setBusy(true);
    setError("");
    try {
      const gone = await api.deleteItem(row.id, tasks);
      onOpenChange(false);
      onDeleted(gone);
    } catch (err) {
      setError((err as Error).message);
    } finally {
      setBusy(false);
    }
  };
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent {...backTo(menu)}>
        <DialogHeader>
          <DialogTitle>
            Delete {epic ? "epic " : ""}
            {row.id}?
          </DialogTitle>
          <DialogDescription className="break-words">“{row.title}”</DialogDescription>
        </DialogHeader>
        <p className="text-sm">
          {epic && tasks > 0 ? `The epic and its ${counted(tasks, "task")} go` : "It goes"} to the project’s trash and can be restored from there. Whatever depends on {epic && tasks > 0 ? "them" : "it"} no longer waits.
        </p>
        <Problem error={error} />
        <DialogFooter>
          <Button type="button" variant="ghost" onClick={() => onOpenChange(false)}>
            Cancel
          </Button>
          <Button type="button" variant="destructive" disabled={busy} onClick={() => void remove()}>
            {epic && tasks > 0 ? `Delete epic and ${counted(tasks, "task")}` : "Delete"}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

// DeleteProjectDialog deletes a project once its key has been typed.
export function DeleteProjectDialog({ open, project, name, menu, onOpenChange, onDeleted }: { open: boolean; project: string; name: string; menu: Menu; onOpenChange: (open: boolean) => void; onDeleted: () => void }) {
  const [holds, setHolds] = useState<Holds | null>(null);
  const [typed, setTyped] = useState("");
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  useEffect(() => {
    if (!open) return;
    let live = true;
    setHolds(null);
    setTyped("");
    setError("");
    api
      .holds(project)
      .then((h) => live && setHolds(h))
      .catch((e: Error) => live && setError(e.message));
    return () => {
      live = false;
    };
  }, [open, project]);
  const agreed = typed.trim().toUpperCase() === project;

  const submit = async (e: FormEvent) => {
    e.preventDefault();
    if (busy || !agreed || !holds) return;
    setBusy(true);
    setError("");
    try {
      await api.deleteProject(project, typed);
      onOpenChange(false);
      onDeleted();
    } catch (err) {
      setError((err as Error).message);
    } finally {
      setBusy(false);
    }
  };

  const numbers: [string, number | undefined][] = [
    ["Epics", holds?.epics],
    ["Tasks", holds?.tasks],
    ["In the trash", holds?.trashed],
    ["Archived", holds?.archived],
  ];
  if (holds?.entries) numbers.splice(2, 0, ["Other entries", holds.entries]);
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent {...backTo(menu)}>
        <form onSubmit={(e) => void submit(e)} className="grid min-w-0 gap-5">
          <DialogHeader>
            <DialogTitle className="break-words">Delete project {name}?</DialogTitle>
            <DialogDescription>Everything in it is deleted for good. This cannot be undone.</DialogDescription>
          </DialogHeader>
          <dl className="grid gap-x-6 rounded-xl border px-4 py-2 text-sm">
            {numbers.map(([what, n]) => (
              <div key={what} className="flex justify-between py-1">
                <dt className="text-muted-foreground">{what}</dt>
                <dd className="font-medium tabular-nums">{n ?? "…"}</dd>
              </div>
            ))}
          </dl>
          <p className="text-sm text-muted-foreground">
            Tasks that moved to another project stay there. The key {project} and its numbers can then be used again, so an old link may lead to something else.
          </p>
          <div className="grid gap-1.5">
            <Label htmlFor="d-key">
              Type <span className="font-mono font-semibold">{project}</span> to confirm
            </Label>
            <Input id="d-key" autoFocus autoComplete="off" autoCapitalize="characters" spellCheck={false} className="w-40" value={typed} onChange={(e) => setTyped(e.target.value)} />
          </div>
          <Problem error={error} />
          <DialogFooter>
            <Button type="button" variant="ghost" onClick={() => onOpenChange(false)}>
              Cancel
            </Button>
            <Button type="submit" variant="destructive" disabled={busy || !agreed || !holds}>
              Delete project
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}
