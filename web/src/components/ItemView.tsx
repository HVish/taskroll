import { useEffect, useRef, useState, type CSSProperties, type FormEvent, type ReactNode } from "react";
import { ArrowRightLeft, ChevronDown, Columns3, Ellipsis, ExternalLink, Link2, Trash2 } from "lucide-react";
import { Button } from "@/components/ui/button";
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuTrigger } from "@/components/ui/dropdown-menu";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { ApiError, api, type Deleted, type Meta, type Row, type Status } from "@/lib/api";
import { EpicIcon, EpicTitles, useEpicTitle } from "@/lib/epics";
import { useProjectMeta } from "@/lib/meta";
import { useWidth } from "@/lib/prefs";
import { boardOf, epicBoard, itemLink, itemPageLink, itemPath, routeLink, type Go } from "@/lib/route";
import { STATUS_NAMES } from "@/lib/status";
import { AssigneeField, PersonName } from "./Assignee";
import { ChildItems } from "./ChildItems";
import { Crumb } from "./Crumb";
import { ComponentField, DependsField, DescriptionField, EpicField, ItemIds, LabelsField, Reference, SizeField, TitleField } from "./fields";
import { ItemState } from "./ItemBadges";
import { Markdown } from "./Markdown";
import { MarkdownEditor } from "./MarkdownEditor";
import { DeleteItemDialog } from "./DeleteDialogs";
import { Avatar } from "./Avatar";
import { MoveDialog } from "./ProjectDialogs";
import { ProjectIcon } from "./ProjectHeader";
import { ResizeHandle } from "./ResizeHandle";
import { StatusLozenge, TypeIcon } from "./StatusIcon";

export interface ItemProps {
  id: string;
  meta: Meta | null;
  version: number; // bumps after any write or poll, so an open item reloads
  onOpen: (id: string) => void;
  placed?: boolean; // the frame names the project already
  controls: ReactNode; // at the top right: how it is shown, and closing it
  onChanged: (msg: string) => void;
  onError: (msg: string) => void;
  // The item goes by another id than the one asked for.
  onResolved: (row: Row) => void;
  go: Go;
  onCreateIn: (epic: Row, title: string) => void; // the whole form for a new item of an epic
  onSorted: () => void; // the tasks of an epic are in another order
  onDeleted: (gone: Deleted) => void;
  onRestore: (id: string) => void;
}

function Field({ label, children }: { label: string; children: ReactNode }) {
  return (
    <>
      <dt className="py-1 text-muted-foreground">{label}</dt>
      <dd className="min-w-0 self-center py-1 break-words">{children}</dd>
    </>
  );
}

const dateTime = (at: string) => new Date(at).toLocaleString(undefined, { dateStyle: "medium", timeStyle: "short" });
// A day has no time zone; without a time it would be read as midnight in UTC.
const day = (date: string) => new Date(date + "T00:00").toLocaleDateString(undefined, { dateStyle: "medium" });

function stamp(at?: string, by?: string) {
  const when = at ? dateTime(at) : "";
  return [when, by && "by " + by].filter(Boolean).join(" ");
}

// ItemView loads one item and shows it, whatever frame it is in.
// heading wraps the title, which a dialog needs as its own.
export function ItemView({ heading, ...props }: ItemProps & { heading: (title: ReactNode) => ReactNode }) {
  const { id, version, onResolved } = props;
  // One item can be asked for by several ids: a former one leads to it, and
  // its id changes when it moves. key stays for as long as it is the same
  // item, so that nothing being written in it is lost.
  const [loaded, setLoaded] = useState<{ asked: string; row: Row; key: string } | null>(null);
  const row = loaded && (loaded.asked === id || loaded.row.id === id) ? loaded.row : null;
  const [missing, setMissing] = useState<{ why: string; restore?: string } | null>(null);

  useEffect(() => {
    let live = true;
    api
      .item(id)
      .then((r) => {
        if (!live) return;
        setLoaded((was) => ({ asked: id, row: r, key: was && (was.asked === id || was.row.id === r.id) ? was.key : r.id }));
        setMissing(null);
      })
      // A reload that fails keeps the item, and what is being typed, in place.
      // One that somebody deleted goes when nothing is.
      .catch((e: Error) => {
        if (!live) return;
        const gone = e instanceof ApiError && (e.status === 410 || e.status === 404);
        if (gone && !document.querySelector("[data-item] [data-dirty]")) setLoaded(null);
        setMissing({ why: e.message, restore: e instanceof ApiError ? e.restore : undefined });
      });
    return () => {
      live = false;
    };
  }, [id, version]);
  const elsewhere = row !== null && row.id !== id;
  useEffect(() => {
    if (row && elsewhere) onResolved(row);
  }, [row?.id, elsewhere, onResolved]);
  const meta = useProjectMeta(row?.project, props.meta, version);

  if (!loaded || !row) {
    return (
      <div className="p-5">
        <div className="flex justify-end">{props.controls}</div>
        {heading(id)}
        <p className="mt-2 text-sm text-muted-foreground first-letter:uppercase">{missing?.why ?? "Loading"}</p>
        {missing?.restore && (
          <Button className="mt-4" onClick={() => props.onRestore(missing.restore!)}>
            Restore {missing.restore}
          </Button>
        )}
      </div>
    );
  }
  return (
    <EpicTitles epics={meta?.epics}>
      <Loaded key={loaded.key} {...props} meta={meta} row={row} setRow={(r) => setLoaded({ ...loaded, row: r })} heading={heading} />
    </EpicTitles>
  );
}

function Loaded({ row, setRow, meta, heading, placed, controls, onOpen, onChanged, onError, go, onCreateIn, onSorted, onDeleted }: ItemProps & { row: Row; setRow: (r: Row) => void; heading: (title: ReactNode) => ReactNode }) {
  const onRow = (r: Row, saved: boolean) => {
    setRow(r);
    if (saved) onChanged(`Saved ${r.id}`);
  };

  // The repository link is the one to put in a document: it outlives this
  // session. Without browse_url, the local address is all there is.
  const copyLink = async () => {
    try {
      await navigator.clipboard.writeText(row.url ?? window.location.origin + itemPath(row.id));
      onChanged(row.url ? "Link copied" : "Local link copied; set browse_url for one that works in docs");
    } catch {
      onError("Could not copy the link");
    }
  };

  const [moving, setMoving] = useState(false);
  const [deleting, setDeleting] = useState(false);
  const menu = useRef<HTMLButtonElement>(null);
  // Both change or end the item, and what is being written in it would be lost.
  const root = useRef<HTMLDivElement>(null);
  const settled = () => {
    if (!root.current?.querySelector("[data-dirty]")) return true;
    onError("Save or cancel what you are writing first");
    return false;
  };
  const task = row.type === "task" || row.type === "bug";
  const epic = row.type === "epic"; // which has no status, size or dependencies of its own
  const project = meta?.hosted ? (meta.name ?? row.project) : undefined;
  const epicTitle = useEpicTitle();
  const details = useWidth("details", 340, 260, 560);
  const labels = Object.fromEntries((meta?.fields ?? []).map((f) => [f.key, f.label]));

  return (
    // The first line stays while the rest scrolls, so closing is in reach.
    <div data-item ref={root} className="@container flex min-h-0 flex-1 flex-col">
      <nav aria-label="Breadcrumb" className="flex min-w-0 shrink-0 items-center gap-1.5 px-5 pt-4 pb-2 text-sm text-muted-foreground sm:px-7">
        {project && !placed && (
          <>
            <Crumb {...routeLink(boardOf(row.project ?? ""), go)} title={`Board of ${project}`} aria-label={project} className="flex min-w-0 items-center gap-1.5">
              <ProjectIcon name={project} className="size-4.5 rounded-md text-[0.625rem]" />
              <span className="truncate max-sm:hidden">{project}</span>
            </Crumb>
            <span aria-hidden>/</span>
          </>
        )}
        {row.epic && (
          <>
            <Crumb {...itemLink(row.epic, onOpen)} title="Open the epic" className="flex min-w-0 items-center gap-1.5">
              <EpicIcon id={row.epic} />
              <span className="truncate">{epicTitle(row.epic)}</span>
            </Crumb>
            <span aria-hidden>/</span>
          </>
        )}
        {epic ? <EpicIcon id={row.id} /> : <TypeIcon type={row.type} />}
        <Crumb {...itemPageLink(row.id, go)} title="Open on a page of its own" className="mr-1 shrink-0">
          {row.id}
        </Crumb>
        <Button variant="ghost" size="icon-xs" onClick={() => void copyLink()} aria-label="Copy link to this item" title="Copy link">
          <Link2 />
        </Button>
        {row.url && !row.url.startsWith(window.location.origin + "/") && (
          <Button variant="ghost" size="icon-xs" asChild>
            <a href={row.url} target="_blank" rel="noopener noreferrer" aria-label="Open in the repository" title="Open in the repository">
              <ExternalLink />
            </a>
          </Button>
        )}
        <span className="-my-1 -mr-2 ml-auto flex shrink-0 items-center">
          {meta?.hosted && (
            <DropdownMenu>
              <DropdownMenuTrigger asChild>
                <Button ref={menu} variant="ghost" size="icon" aria-label="Actions" title="Actions">
                  <Ellipsis />
                </Button>
              </DropdownMenuTrigger>
              <DropdownMenuContent align="end" className="min-w-40">
                <DropdownMenuItem variant="destructive" onSelect={() => settled() && setDeleting(true)}>
                  <Trash2 /> Delete
                </DropdownMenuItem>
              </DropdownMenuContent>
            </DropdownMenu>
          )}
          {controls}
        </span>
      </nav>
      <div className="min-h-0 flex-1 overflow-y-auto">
        <header className="px-5 pb-3 sm:px-7">{heading(<TitleField row={row} onRow={onRow} />)}</header>

        <div style={{ "--details": `${details.px}px` } as CSSProperties} className="grid grid-cols-1 gap-7 px-5 pt-2 pb-8 sm:px-7 @2xl:grid-cols-[minmax(0,1fr)_min(var(--details),50%)] @2xl:gap-10">
          <aside aria-label="Details" className="relative grid content-start gap-3 text-sm @2xl:order-last">
            <ResizeHandle label="Details width" width={details} side="left" className="-left-6.5 hidden @2xl:flex" />
            {epic ? (
              <Button variant="outline" className="justify-self-start" asChild>
                <a {...routeLink(epicBoard(meta?.hosted ? (row.project ?? "") : "", row.id), go)}>
                  <Columns3 data-icon="inline-start" /> Show on board
                </a>
              </Button>
            ) : (
              <StatusField row={row} statuses={meta?.statuses ?? []} setRow={setRow} onChanged={onChanged} onError={onError} />
            )}
            <div className="rounded-2xl border">
              <h3 className="border-b px-4 py-2.5 font-semibold">Details</h3>
              <dl className="px-4 py-3 grid grid-cols-[5.5rem_minmax(0,1fr)] items-start gap-x-3 gap-y-0.5">
                {project && (
                  <Field label="Project">
                    {task && (meta?.projects?.length ?? 0) > 1 ? (
                      <Button
                        size="sm"
                        variant="ghost"
                        className="-my-1 -ml-3 max-w-full font-normal"
                        title="Move to another project"
                        aria-label={`Project: ${project}. Move to another`}
                        onClick={() => settled() && setMoving(true)}
                      >
                        <span className="truncate">{project}</span>
                        <ArrowRightLeft data-icon="inline-end" className="text-muted-foreground" />
                      </Button>
                    ) : (
                      project
                    )}
                  </Field>
                )}
                <Field label="Type">{row.type}</Field>
                {meta && task && (meta.hosted || row.assignee) && (
                  <Field label="Assignee">{meta.hosted ? <AssigneeField row={row} meta={meta} onRow={onRow} /> : <PersonName person={row.assignee} />}</Field>
                )}
                {meta && !epic && (
                  <Field label="Size">
                    <SizeField row={row} meta={meta} onRow={onRow} />
                  </Field>
                )}
                {meta && row.epic && (
                  <Field label="Epic">
                    <EpicField row={row} meta={meta} onRow={onRow} onOpen={onOpen} />
                  </Field>
                )}
                {meta && task && (meta.hosted || meta.project) && (
                  <Field label="Component">
                    <ComponentField row={row} meta={meta} onRow={onRow} />
                  </Field>
                )}
                {meta && !epic && (
                  <Field label="Labels">
                    <LabelsField row={row} meta={meta} onRow={onRow} />
                  </Field>
                )}
                {Object.entries(row.fields ?? {}).map(([k, v]) => (
                  <Field key={k} label={labels[k] ?? k}>
                    {v}
                  </Field>
                ))}
                {!epic && (
                  <Field label="Depends on">
                    <DependsField row={row} onRow={onRow} onOpen={onOpen} onError={onError} />
                  </Field>
                )}
                {(row.blocked_by?.length ?? 0) > 0 && (
                  <Field label="Blocked by">
                    <ItemIds ids={row.blocked_by!} onOpen={onOpen} />
                  </Field>
                )}
                {(row.dependents?.length ?? 0) > 0 && (
                  <Field label="Unblocks">
                    <ItemIds ids={row.dependents!} onOpen={onOpen} />
                  </Field>
                )}
                {(row.closes?.length ?? 0) > 0 && (
                  <Field label="Closes">
                    <span className="flex flex-wrap gap-x-2">
                      {row.closes!.map((c) => (
                        <Reference key={c} row={row} entry={c} onOpen={onOpen} />
                      ))}
                    </span>
                  </Field>
                )}
                {(row.notes ?? []).map((n, i) => (
                  <Field key={i} label="Note">
                    {n}
                  </Field>
                ))}
                {row.done && <Field label="Done">{row.done}</Field>}
              </dl>
            </div>
            <div className="grid gap-1 px-1 text-xs text-muted-foreground">
              {(row.former?.length ?? 0) > 0 && <p>Formerly {row.former!.join(", ")}</p>}
              {(row.created_at || row.created_by) && <p>Created {stamp(row.created_at, row.created_by)}</p>}
              {(row.closed_at || row.closed_by) && <p>Closed {stamp(row.closed_at, row.closed_by)}</p>}
            </div>
          </aside>

          <div className="grid min-w-0 grid-cols-1 content-start gap-6">
            <DescriptionField row={row} onRow={onRow} />
            {row.outro?.trim() && <Markdown text={row.outro} />}
            {epic && meta && <ChildItems epic={row} meta={meta} setEpic={setRow} onOpen={onOpen} onCreate={(title) => onCreateIn(row, title)} onChanged={onChanged} onSorted={onSorted} onError={onError} />}
            <Comments row={row} actor={meta?.actor ?? "?"} setRow={setRow} onChanged={onChanged} onError={onError} />
          </div>
        </div>
      </div>
      {meta?.hosted && <DeleteItemDialog open={deleting} row={row} menu={menu} onOpenChange={setDeleting} onDeleted={onDeleted} />}
      {meta?.hosted && (
        <MoveDialog
          open={moving}
          row={row}
          meta={meta}
          onOpenChange={setMoving}
          onMoved={(r) => {
            setRow(r);
            onChanged(`${row.id} is now ${r.id}`);
          }}
        />
      )}
    </div>
  );
}

interface PartProps {
  row: Row;
  setRow: (r: Row) => void;
  onChanged: (msg: string) => void;
  onError: (msg: string) => void;
}

const STATUS_BUTTON: Record<Status, string> = {
  todo: "bg-foreground/10 text-foreground hover:bg-foreground/15",
  in_progress: "bg-sky-700 text-white hover:bg-sky-800",
  in_review: "bg-violet-700 text-white hover:bg-violet-800",
  done: "bg-emerald-700 text-white hover:bg-emerald-800",
  dropped: "bg-foreground/10 text-muted-foreground hover:bg-foreground/15",
};

function StatusField({ row, statuses, setRow, onChanged, onError }: PartProps & { statuses: Status[] }) {
  const [shipped, setShipped] = useState("");
  const [dated, setDated] = useState(false); // done on a day other than today
  const [busy, setBusy] = useState(false);

  const move = async (status: Status) => {
    setBusy(true);
    try {
      const r = await api.setStatus(row.id, row.status, status, status === "done" ? shipped || undefined : undefined);
      setRow(r);
      onChanged(`${r.id} is ${STATUS_NAMES[status].toLowerCase()}`);
    } catch (e) {
      if (e instanceof ApiError && e.item) setRow(e.item);
      onError((e as Error).message);
    } finally {
      setBusy(false);
    }
  };

  const open = row.status !== "done" && row.status !== "dropped";
  return (
    <div className="flex flex-wrap items-center gap-3">
      <DropdownMenu>
        <DropdownMenuTrigger asChild>
          <Button disabled={busy} className={STATUS_BUTTON[row.status]} aria-label={`Status: ${STATUS_NAMES[row.status]}`}>
            {STATUS_NAMES[row.status]}
            <ChevronDown data-icon="inline-end" />
          </Button>
        </DropdownMenuTrigger>
        <DropdownMenuContent align="start">
          {statuses
            .filter((s) => s !== row.status)
            .map((s) => (
              <DropdownMenuItem key={s} onSelect={() => void move(s)}>
                <StatusLozenge status={s} />
              </DropdownMenuItem>
            ))}
          {open && <DropdownMenuItem onSelect={() => setDated(true)}>Done on another day</DropdownMenuItem>}
        </DropdownMenuContent>
      </DropdownMenu>
      <ItemState row={row} />
      {open && dated && (
        <form
          className="flex w-full items-end gap-2"
          onSubmit={(e) => {
            e.preventDefault();
            void move("done");
          }}
        >
          <div className="grid flex-1 gap-1">
            <Label htmlFor="shipped" className="text-xs text-muted-foreground">
              Done on
            </Label>
            <Input id="shipped" type="date" required value={shipped} onChange={(e) => setShipped(e.target.value)} />
          </div>
          <Button type="submit" disabled={busy || !shipped}>
            Mark done
          </Button>
        </form>
      )}
    </div>
  );
}

function Comments({ row, actor, setRow, onChanged, onError }: PartProps & { actor: string }) {
  const [comment, setComment] = useState("");
  const [sent, setSent] = useState(0);
  const [busy, setBusy] = useState(false);

  const add = async (e?: FormEvent) => {
    e?.preventDefault();
    if (busy || !comment.trim()) return;
    setBusy(true);
    try {
      const r = await api.comment(row.id, comment.trim());
      setRow(r);
      setComment("");
      setSent((n) => n + 1);
      onChanged(`Comment added to ${r.id}`);
    } catch (err) {
      onError((err as Error).message);
    } finally {
      setBusy(false);
    }
  };

  return (
    <section aria-label="Activity" className="grid grid-cols-1 gap-4">
      <h3 className="text-sm font-semibold">
        Activity <span className="font-normal text-muted-foreground">{row.comments?.length ?? 0}</span>
        {(row.comments?.length ?? 0) > 1 && <span className="ml-2 text-xs font-normal text-muted-foreground">Newest first</span>}
      </h3>
      <form data-editing={comment ? true : undefined} onSubmit={(e) => void add(e)} className="grid grid-cols-[auto_minmax(0,1fr)] gap-x-3">
        <Avatar name={actor} />
        <div className="grid gap-2">
          {/* The key takes the editor back to writing once a comment is sent. */}
          <MarkdownEditor key={sent} label="Add a comment" placeholder="Add a comment (markdown)" dirty={comment.trim() !== ""} value={comment} onChange={setComment} onSubmit={() => void add()} />
          {comment.trim() && (
            <Button type="submit" className="justify-self-start" disabled={busy}>
              Save
            </Button>
          )}
        </div>
      </form>
      <ol aria-label="Comments, newest first" className="grid grid-cols-1 gap-5">
        {[...(row.comments ?? [])].reverse().map((c, i, list) => (
          <li key={list.length - i} className="grid grid-cols-[auto_minmax(0,1fr)] gap-x-3">
            <Avatar name={c.author ?? "?"} />
            <div>
              <p className="mb-1 pt-2 text-sm">
                <span className="font-medium">{c.author ?? "unknown"}</span>{" "}
                <time dateTime={c.at ?? c.date} className="ml-1 text-xs text-muted-foreground">
                  {c.at ? dateTime(c.at) : day(c.date)}
                </time>
              </p>
              <Markdown text={c.body} />
            </div>
          </li>
        ))}
      </ol>
    </section>
  );
}
