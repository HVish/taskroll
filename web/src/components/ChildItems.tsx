import { useRef, useState, type FormEvent } from "react";
import { ChevronDown } from "lucide-react";
import { Button } from "@/components/ui/button";
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuTrigger } from "@/components/ui/dropdown-menu";
import { Input } from "@/components/ui/input";
import { ApiError, api, type Meta, type Row, type Status } from "@/lib/api";
import { itemLink } from "@/lib/route";
import { STATUS_NAMES } from "@/lib/status";
import { cn } from "@/lib/utils";
import { AssigneeAvatar } from "./Assignee";
import { ComponentTag, ItemState, SizeBadge } from "./ItemBadges";
import { Progress, share } from "./Progress";
import { DropLine, SortHandle, SortSaid, useSorting } from "./Sorting";
import { StatusLozenge, TypeIcon } from "./StatusIcon";

interface Props {
  epic: Row;
  meta: Meta;
  setEpic: (epic: Row) => void;
  onOpen: (id: string) => void;
  onCreate: (title: string) => void; // in the whole form
  onChanged: (msg: string) => void;
  onSorted: () => void;
  onError: (msg: string) => void;
}

function StatusMenu({ row, statuses, onMove }: { row: Row; statuses: Status[]; onMove: (s: Status) => Promise<void> }) {
  const [busy, setBusy] = useState(false);
  const move = async (s: Status) => {
    setBusy(true);
    await onMove(s);
    setBusy(false);
  };
  return (
    <DropdownMenu>
      <DropdownMenuTrigger asChild>
        <button
          type="button"
          disabled={busy}
          aria-label={`Status of ${row.id}: ${STATUS_NAMES[row.status]}`}
          className="relative inline-flex items-center gap-0.5 rounded-lg py-1 outline-none hover:bg-foreground/8 focus-visible:ring-2 focus-visible:ring-ring disabled:opacity-50"
        >
          <StatusLozenge status={row.status} />
          <ChevronDown aria-hidden className="size-3 text-muted-foreground" />
        </button>
      </DropdownMenuTrigger>
      <DropdownMenuContent align="end">
        {statuses
          .filter((s) => s !== row.status)
          .map((s) => (
            <DropdownMenuItem key={s} onSelect={() => void move(s)}>
              <StatusLozenge status={s} />
            </DropdownMenuItem>
          ))}
      </DropdownMenuContent>
    </DropdownMenu>
  );
}

// ChildItems is what belongs to an epic: how far it is, each item, and a line
// to add one. The list scrolls by itself, so hundreds of items leave the
// comments below them in reach.
export function ChildItems({ epic, meta, setEpic, onOpen, onCreate, onChanged, onSorted, onError }: Props) {
  const [title, setTitle] = useState("");
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const list = useRef<HTMLUListElement>(null);
  const items = epic.children ?? [];
  const counted = items.filter((r) => r.status !== "dropped");
  const done = counted.filter((r) => r.status === "done").length;
  const active = counted.filter((r) => r.status === "in_progress" || r.status === "in_review").length;
  const dropped = items.length - counted.length;
  // Where an id has a prefix somebody chooses, the one in use goes on. An
  // epic without any needs the whole form, which asks.
  const parts = items.some((r) => r.component); // else the titles have the room
  const assigned = items.some((r) => r.assignee);
  const keyed = meta.hosted || !!meta.project;
  const series = meta.series[epic.id]?.[0];

  const sorting = useSorting({
    ids: items.map((r) => r.id),
    apply: (ids) => setEpic({ ...epic, children: ids.flatMap((id) => items.find((r) => r.id === id) ?? []) }),
    onSettled: onSorted,
    onError,
  });

  const put = (r: Row) => setEpic({ ...epic, children: items.map((x) => (x.id === r.id ? r : x)) });
  const move = async (row: Row, status: Status) => {
    try {
      put(await api.setStatus(row.id, row.status, status));
      onChanged(`${row.id} is ${STATUS_NAMES[status].toLowerCase()}`);
    } catch (e) {
      if (e instanceof ApiError && e.item) put(e.item);
      onError((e as Error).message);
    }
  };
  const add = async (e: FormEvent) => {
    e.preventDefault();
    if (busy || !title.trim()) return;
    setBusy(true);
    setError("");
    try {
      const r = await api.addTask({ project: meta.hosted ? epic.project : undefined, epic: epic.id, series: keyed ? undefined : series, title: title.trim() });
      setEpic({ ...epic, children: [...items, r] });
      setTitle("");
      onChanged(`Added ${r.id}`);
      window.requestAnimationFrame(() => list.current?.scrollTo({ top: list.current.scrollHeight }));
    } catch (err) {
      setError((err as Error).message);
    } finally {
      setBusy(false);
    }
  };

  return (
    <section aria-label="Child items" className="@container grid grid-cols-1 gap-2.5">
      <h3 className="text-sm font-semibold">
        Child items <span className="font-normal text-muted-foreground">{items.length}</span>
      </h3>
      {counted.length > 0 && (
        <div className="flex items-center gap-3 text-xs text-muted-foreground tabular-nums">
          <Progress name={epic.title} done={done} active={active} total={counted.length} />
          <span>
            {done} of {counted.length} done · {share(done, counted.length)}%
          </span>
        </div>
      )}
      <div className="rounded-2xl border bg-card">
        {items.length === 0 ? (
          <p className="px-3 py-5 text-center text-sm text-muted-foreground">Nothing belongs to this epic yet</p>
        ) : (
          <ul ref={list} data-sorting className="max-h-[min(22rem,60dvh)] overflow-y-auto rounded-t-2xl">
            {items.map((row) => (
              <li
                key={row.id}
                data-sort={row.id}
                className={cn(
                  "group/row relative grid min-h-10 grid-cols-[minmax(0,1fr)_auto] items-center gap-x-3 border-b border-border/60 py-1.5 pr-3 pl-6 text-sm last:border-b-0 hover:bg-accent/60",
                  parts ? "@xl:grid-cols-[minmax(0,1fr)_minmax(0,5rem)_auto_4rem_6.5rem]" : "@xl:grid-cols-[minmax(0,1fr)_auto_4rem_6.5rem]",
                  sorting.drag?.id === row.id && "opacity-50",
                )}
              >
                <SortHandle id={row.id} sorting={sorting} className="absolute left-0.5" />
                <DropLine id={row.id} sorting={sorting} />
                <span className="flex min-w-0 items-center gap-x-2 @max-md:flex-wrap">
                  <TypeIcon type={row.type} />
                  <span className={cn("shrink-0 text-xs font-medium text-muted-foreground", !counted.includes(row) && "line-through")}>{row.id}</span>
                  <span className="flex min-w-0 items-center gap-2 @md:hidden">
                    <ItemState row={row} />
                    <ComponentTag row={row} />
                  </span>
                  {/* The link covers the row; the status is above it. */}
                  <a
                    {...itemLink(row.id, onOpen)}
                    title={row.title}
                    className={cn(
                      "min-w-0 outline-none after:absolute after:inset-0 focus-visible:after:ring-2 focus-visible:after:ring-ring focus-visible:after:ring-inset @max-md:basis-full @md:truncate",
                      row.status === "dropped" && "text-muted-foreground line-through",
                    )}
                  >
                    {row.title}
                  </a>
                </span>
                {parts && (
                  <span className="flex min-w-0 @max-xl:hidden">
                    <ComponentTag row={row} />
                  </span>
                )}
                <span className="flex items-center gap-2 @max-xl:hidden">
                  <span className="flex w-7 justify-center">{row.size && <SizeBadge size={row.size} />}</span>
                  {assigned && (
                    <span className="flex w-6">
                      <AssigneeAvatar row={row} />
                    </span>
                  )}
                </span>
                <span className="@max-xl:hidden">
                  <ItemState row={row} />
                </span>
                <span className="flex items-center justify-end gap-2">
                  <span className="contents @xl:hidden">
                    <span className="flex max-w-40 items-center gap-2 @max-md:hidden">
                      <ComponentTag row={row} />
                      <ItemState row={row} />
                    </span>
                    {row.size && <SizeBadge size={row.size} />}
                    <AssigneeAvatar row={row} />
                  </span>
                  <StatusMenu row={row} statuses={meta.statuses} onMove={(s) => move(row, s)} />
                </span>
              </li>
            ))}
          </ul>
        )}
        <form onSubmit={(e) => void add(e)} data-editing={title ? true : undefined} data-dirty={title.trim() !== "" || undefined} className="flex items-center gap-2 border-t p-2">
          {(keyed || series) && (
            <>
              <Input aria-label="Title of a new child item" placeholder="Add a child item" autoComplete="off" className="h-8 min-w-0 flex-1" value={title} onChange={(e) => setTitle(e.target.value)} />
              {title.trim() && (
                <Button type="submit" size="sm" disabled={busy}>
                  Add
                </Button>
              )}
            </>
          )}
          <Button
            type="button"
            size="sm"
            variant="ghost"
            title="Create an item in this epic with its description, size and the rest"
            onClick={() => {
              onCreate(title);
              setTitle("");
            }}
          >
            {keyed || series ? "All fields" : "Create a child item"}
          </Button>
        </form>
      </div>
      <SortSaid sorting={sorting} />
      {error && (
        <p role="alert" className="text-sm text-destructive first-letter:uppercase">
          {error}
        </p>
      )}
      {dropped > 0 && <p className="text-xs text-muted-foreground">{dropped} dropped, not counted</p>}
    </section>
  );
}
