import { useEffect, useState, type FormEvent, type ReactNode } from "react";
import { ChevronDown, ExternalLink, Link2, Maximize2 } from "lucide-react";
import { Button } from "@/components/ui/button";
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuTrigger } from "@/components/ui/dropdown-menu";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { ApiError, api, type Meta, type Row, type Status } from "@/lib/api";
import { itemPath } from "@/lib/route";
import { STATUS_DOT, STATUS_NAMES } from "@/lib/status";
import { cn } from "@/lib/utils";
import { DependsField, DescriptionField, EpicField, ItemIds, LabelsField, Reference, SizeField, TitleField } from "./fields";
import { ItemBadges } from "./ItemBadges";
import { Markdown } from "./Markdown";
import { MarkdownEditor } from "./MarkdownEditor";

export interface ItemProps {
  id: string;
  meta: Meta | null;
  version: number; // bumps after any write or poll, so an open item reloads
  onOpen: (id: string) => void;
  onOpenPage?: () => void; // from the panel to the item's own page
  onChanged: (msg: string) => void;
  onError: (msg: string) => void;
}

function Field({ label, children }: { label: string; children: ReactNode }) {
  return (
    <>
      <dt className="py-1 text-muted-foreground">{label}</dt>
      <dd className="min-w-0 self-center py-1 break-words">{children}</dd>
    </>
  );
}

function stamp(at?: string, by?: string) {
  const when = at ? new Date(at).toLocaleString(undefined, { dateStyle: "medium", timeStyle: "short" }) : "";
  return [when, by && "by " + by].filter(Boolean).join(" ");
}

// ItemView loads one item and shows it, in the panel and on its own page.
// heading wraps the title, which the panel needs as its dialog's title.
export function ItemView({ heading, ...props }: ItemProps & { heading: (title: ReactNode) => ReactNode }) {
  const { id, version } = props;
  const [row, setRow] = useState<Row | null>(null);
  const [missing, setMissing] = useState("");

  useEffect(() => {
    let live = true;
    api
      .item(id)
      .then((r) => live && (setRow(r), setMissing("")))
      // A reload that fails keeps the item, and what is being typed, in place.
      .catch((e: Error) => live && setMissing(e.message));
    return () => {
      live = false;
    };
  }, [id, version]);

  if (!row || row.id.toLowerCase() !== id.toLowerCase()) {
    return (
      <div className="p-4">
        {heading(id)}
        <p className="mt-2 text-sm text-muted-foreground">{missing || "Loading"}</p>
      </div>
    );
  }
  return <Loaded key={row.id} {...props} row={row} setRow={setRow} heading={heading} />;
}

function Loaded({ row, setRow, meta, heading, onOpen, onOpenPage, onChanged, onError }: ItemProps & { row: Row; setRow: (r: Row) => void; heading: (title: ReactNode) => ReactNode }) {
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

  const labels = Object.fromEntries((meta?.fields ?? []).map((f) => [f.key, f.label]));

  return (
    <div className="@container">
      <header className="grid gap-2 px-4 pt-4 pb-2">
        <div className="flex items-center gap-1 font-mono text-xs text-muted-foreground">
          <span className="mr-1">{row.id}</span>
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
          {onOpenPage && (
            <Button variant="ghost" size="icon-xs" asChild>
              <a
                href={itemPath(row.id)}
                aria-label="Open as a page"
                title="Open as a page"
                onClick={(e) => {
                  if (e.metaKey || e.ctrlKey || e.shiftKey) return;
                  e.preventDefault();
                  onOpenPage();
                }}
              >
                <Maximize2 />
              </a>
            </Button>
          )}
        </div>
        {heading(<TitleField row={row} onRow={onRow} />)}
        <ItemBadges row={row} />
      </header>

      <div className="grid grid-cols-1 gap-6 px-4 pt-2 pb-8 @2xl:grid-cols-[minmax(0,1fr)_17rem]">
        <aside aria-label="Details" className="grid content-start gap-4 text-sm @2xl:order-last @2xl:border-l @2xl:pl-5">
          <StatusField row={row} statuses={meta?.statuses ?? []} setRow={setRow} onChanged={onChanged} onError={onError} />
          <dl className="grid grid-cols-[6rem_minmax(0,1fr)] items-start gap-x-3">
            <Field label="Type">{row.type}</Field>
            {meta && (
              <Field label="Size">
                <SizeField row={row} meta={meta} onRow={onRow} />
              </Field>
            )}
            {meta && row.epic && (
              <Field label="Epic">
                <EpicField row={row} meta={meta} onRow={onRow} />
              </Field>
            )}
            {meta && (
              <Field label="Labels">
                <LabelsField row={row} meta={meta} onRow={onRow} />
              </Field>
            )}
            {Object.entries(row.fields ?? {}).map(([k, v]) => (
              <Field key={k} label={labels[k] ?? k}>
                {v}
              </Field>
            ))}
            <Field label="Depends on">
              <DependsField row={row} onRow={onRow} onOpen={onOpen} onError={onError} />
            </Field>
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
            {(row.created_at || row.created_by) && <Field label="Created">{stamp(row.created_at, row.created_by)}</Field>}
            {(row.closed_at || row.closed_by) && <Field label="Closed">{stamp(row.closed_at, row.closed_by)}</Field>}
          </dl>
        </aside>

        <div className="grid min-w-0 grid-cols-1 content-start gap-6">
          <DescriptionField row={row} onRow={onRow} />
          <Comments row={row} setRow={setRow} onChanged={onChanged} onError={onError} />
        </div>
      </div>
    </div>
  );
}

interface PartProps {
  row: Row;
  setRow: (r: Row) => void;
  onChanged: (msg: string) => void;
  onError: (msg: string) => void;
}

function StatusField({ row, statuses, setRow, onChanged, onError }: PartProps & { statuses: Status[] }) {
  const [shipped, setShipped] = useState("");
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
    <div className="flex flex-wrap items-end gap-3">
      <DropdownMenu>
        <DropdownMenuTrigger asChild>
          <Button variant="outline" disabled={busy} aria-label={`Status: ${STATUS_NAMES[row.status]}`}>
            <span className={cn("size-2 rounded-full", STATUS_DOT[row.status])} />
            {STATUS_NAMES[row.status]}
            <ChevronDown data-icon="inline-end" />
          </Button>
        </DropdownMenuTrigger>
        <DropdownMenuContent align="start">
          {statuses
            .filter((s) => s !== row.status)
            .map((s) => (
              <DropdownMenuItem key={s} onSelect={() => void move(s)}>
                <span className={cn("size-2 rounded-full", STATUS_DOT[s])} />
                {STATUS_NAMES[s]}
              </DropdownMenuItem>
            ))}
        </DropdownMenuContent>
      </DropdownMenu>
      {open && (
        <div className="flex flex-col gap-1">
          <Label htmlFor="shipped" className="text-xs text-muted-foreground">
            Shipped on (for Done; empty is today)
          </Label>
          <Input id="shipped" type="date" className="w-44" value={shipped} onChange={(e) => setShipped(e.target.value)} />
        </div>
      )}
    </div>
  );
}

function Comments({ row, setRow, onChanged, onError }: PartProps) {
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
    <section aria-label="Comments" className="grid grid-cols-1 gap-3">
      <h3 className="text-sm font-medium">
        Comments <span className="text-muted-foreground">{row.comments?.length ?? 0}</span>
      </h3>
      <ol className="grid grid-cols-1 gap-3">
        {(row.comments ?? []).map((c, i) => (
          <li key={i} className="min-w-0 rounded-lg border bg-muted/30 p-3">
            <div className="mb-1 text-xs text-muted-foreground">
              {c.author ?? "unknown"} · {c.date}
            </div>
            <Markdown text={c.body} />
          </li>
        ))}
      </ol>
      <form data-editing={comment ? true : undefined} onSubmit={(e) => void add(e)} className="grid gap-2">
        {/* The key takes the editor back to writing once a comment is sent. */}
        <MarkdownEditor
          key={sent}
          label="Add a comment"
          placeholder="Add a comment (markdown)"
          dirty={comment.trim() !== ""}
          value={comment}
          onChange={setComment}
          onSubmit={() => void add()}
        />
        <Button type="submit" className="justify-self-end" disabled={busy || !comment.trim()}>
          Comment
        </Button>
      </form>
    </section>
  );
}
