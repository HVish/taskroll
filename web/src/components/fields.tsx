import { useState, type ReactNode } from "react";
import { ArrowUpRight, Pencil, Plus, X } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Command, CommandEmpty, CommandGroup, CommandInput, CommandItem, CommandList } from "@/components/ui/command";
import { Popover, PopoverContent, PopoverTrigger } from "@/components/ui/popover";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { Textarea } from "@/components/ui/textarea";
import type { Meta, Row } from "@/lib/api";
import { useField, valueOf } from "@/lib/edit";
import { EpicIcon } from "@/lib/epics";
import { findItems, useAllItems } from "@/lib/items";
import { itemLink } from "@/lib/route";
import { Markdown } from "./Markdown";
import { MarkdownEditor } from "./MarkdownEditor";

export type OnRow = (row: Row, saved: boolean) => void;

// Refused says why a choice was not saved, and offers it again over the
// newer value the field now shows.
export function Refused({ error, mine, onRetry, onClear }: { error: string; mine: string | null; onRetry: () => void; onClear: () => void }) {
  if (!error) return null;
  return (
    <div role="alert" className="mt-1 grid gap-1.5 text-xs text-destructive">
      <p className="first-letter:uppercase">{error}.</p>
      {mine !== null && (
        <div className="flex flex-wrap gap-1.5">
          <Button size="xs" variant="outline" className="max-w-full" onClick={onRetry}>
            <span className="truncate">Change to {mine || "none"} anyway</span>
          </Button>
          <Button size="xs" variant="ghost" onClick={onClear}>
            Keep this
          </Button>
        </div>
      )}
    </div>
  );
}

// Newer shows what the server holds beside an unsaved text, after a refusal.
function Newer({ error, children }: { error: string; children: ReactNode }) {
  return (
    <div role="alert" className="grid gap-2 rounded-lg border border-amber-500/50 p-3 text-sm">
      <p className="text-xs text-amber-700 first-letter:uppercase dark:text-amber-400">{error}. Yours is kept below. It now reads:</p>
      <div className="max-h-60 overflow-y-auto">{children}</div>
    </div>
  );
}

function EditButtons({ busy, stale, blank, onCancel }: { busy: boolean; stale: boolean; blank?: boolean; onCancel: () => void }) {
  return (
    <div className="flex justify-end gap-2">
      <Button type="button" size="sm" variant="ghost" onClick={onCancel}>
        {stale ? "Keep the newer one" : "Cancel"}
      </Button>
      <Button type="submit" size="sm" disabled={busy || blank}>
        {stale ? "Save mine over it" : "Save"}
      </Button>
    </div>
  );
}

// useDraft is a text being edited: what it began from, and the draft. After
// a refusal the newer value is on the page, so that is what a second save
// starts from.
function useDraft(row: Row, key: "title" | "description" | "intro", onRow: OnRow) {
  const field = useField(row, key, onRow);
  const [draft, setDraft] = useState<{ from: string; text: string; stale: boolean } | null>(null);
  const now = valueOf(row, key);
  const end = () => {
    field.clear();
    setDraft(null);
  };
  return {
    ...field,
    stale: draft?.stale ?? false,
    now,
    draft: draft?.text ?? null,
    dirty: draft !== null && draft.text.trim() !== draft.from.trim(),
    begin: () => setDraft({ from: now, text: now.trim(), stale: false }),
    change: (text: string) => setDraft((d) => d && { ...d, text }),
    end,
    submit: async () => {
      if (!draft || field.busy) return;
      const from = draft.stale ? now : draft.from;
      if (draft.text.trim() === from.trim()) return end();
      const result = await field.save(draft.text, from);
      if (result === "saved") setDraft(null);
      if (result === "stale") setDraft((d) => d && { ...d, stale: true });
    },
  };
}

export function TitleField({ row, onRow }: { row: Row; onRow: OnRow }) {
  const d = useDraft(row, "title", onRow);
  if (d.draft === null) {
    return (
      <button type="button" onClick={d.begin} title="Edit the title" className="group -mx-2 flex w-full items-start gap-2 rounded-lg px-2 py-1 text-left hover:bg-muted">
        <span className="min-w-0 break-words">{row.title}</span>
        <Pencil aria-hidden className="mt-1.5 size-3.5 shrink-0 text-muted-foreground opacity-0 group-hover:opacity-100 group-focus-visible:opacity-100" />
      </button>
    );
  }
  return (
    <form
      data-editing
      data-dirty={d.dirty || undefined}
      className="grid gap-2 font-normal"
      onSubmit={(e) => {
        e.preventDefault();
        void d.submit();
      }}
      onKeyDown={(e) => e.key === "Escape" && d.end()}
    >
      {d.stale && <Newer error={d.error}>{d.now}</Newer>}
      <Textarea
        aria-label="Title"
        autoFocus
        rows={2}
        value={d.draft}
        onChange={(e) => d.change(e.target.value.replace(/\n/g, " "))}
        onKeyDown={(e) => {
          if (e.key === "Enter") {
            e.preventDefault();
            void d.submit();
          }
        }}
      />
      {d.error && !d.stale && (
        <p role="alert" className="text-sm text-destructive">
          {d.error}
        </p>
      )}
      <EditButtons busy={d.busy} stale={d.stale} blank={!d.draft.trim()} onCancel={d.end} />
    </form>
  );
}

export function DescriptionField({ row, onRow }: { row: Row; onRow: OnRow }) {
  const d = useDraft(row, row.type === "epic" ? "intro" : "description", onRow);
  if (d.draft === null) {
    return (
      <section aria-label="Description" className="grid grid-cols-1 gap-2">
        <div className="flex items-center gap-2">
          <h3 className="text-sm font-semibold">Description</h3>
          <Button size="xs" variant="ghost" onClick={d.begin} aria-label="Edit the description">
            <Pencil data-icon="inline-start" /> Edit
          </Button>
        </div>
        {d.now.trim() ? (
          // A click starts editing, except one that follows a link or ends a
          // selection. The button above is the same for the keyboard.
          <div
            className="-mx-2 cursor-text rounded-lg px-2 py-1 hover:bg-muted/50"
            onClick={(e) => {
              if (!(e.target as Element).closest("a") && !window.getSelection()?.toString()) d.begin();
            }}
          >
            <Markdown text={d.now} />
          </div>
        ) : (
          <button type="button" onClick={d.begin} className="rounded-lg border border-dashed px-3 py-4 text-left text-sm text-muted-foreground hover:bg-muted/50">
            Add a description
          </button>
        )}
      </section>
    );
  }
  return (
    <form
      data-editing
      aria-label="Description"
      className="grid grid-cols-1 gap-2"
      onSubmit={(e) => {
        e.preventDefault();
        void d.submit();
      }}
      onKeyDown={(e) => e.key === "Escape" && !d.dirty && d.end()}
    >
      <h3 className="text-sm font-semibold">Description</h3>
      {d.stale && <Newer error={d.error}>{d.now.trim() ? <Markdown text={d.now} /> : "(empty)"}</Newer>}
      <MarkdownEditor label="Description (markdown)" rows={10} autoFocus dirty={d.dirty} value={d.draft} onChange={d.change} onSubmit={() => void d.submit()} />
      {d.error && !d.stale && (
        <p role="alert" className="text-sm text-destructive">
          {d.error}
        </p>
      )}
      <EditButtons busy={d.busy} stale={d.stale} onCancel={d.end} />
    </form>
  );
}

const NONE = "__none";

export function SizeField({ row, meta, onRow }: { row: Row; meta: Meta; onRow: OnRow }) {
  const f = useField(row, "size", onRow);
  return (
    <>
      <Select value={row.size || NONE} onValueChange={(v) => void f.save(v === NONE ? "" : v)} disabled={f.busy}>
        <SelectTrigger size="sm" aria-label="Size" className="-my-1 -ml-3 bg-transparent hover:bg-muted">
          <SelectValue />
        </SelectTrigger>
        <SelectContent>
          <SelectItem value={NONE}>None</SelectItem>
          {(meta.sizes ?? []).map((s) => (
            <SelectItem key={s} value={s}>
              {s}
              {s === row.size && row.size_note}
            </SelectItem>
          ))}
        </SelectContent>
      </Select>
      <Refused error={f.error} mine={f.mine} onRetry={() => void f.save(f.mine!)} onClear={f.clear} />
    </>
  );
}

// ComponentField picks one of the components in use, or a new one: there is
// no other list of them.
export function ComponentField({ row, meta, onRow }: { row: Row; meta: Meta; onRow: OnRow }) {
  const f = useField(row, "component", onRow);
  const [open, setOpen] = useState(false);
  const [text, setText] = useState("");
  const known = meta.components ?? [];
  const typed = slug(text);
  const pick = (c: string) => {
    setOpen(false);
    setText("");
    if (c !== (row.component ?? "")) void f.save(c);
  };
  return (
    <>
      <Popover modal open={open} onOpenChange={(o) => (setOpen(o), setText(""))}>
        <PopoverTrigger asChild>
          <Button size="sm" variant="ghost" className="-my-1 -ml-3 max-w-full font-normal" aria-label={`Component: ${row.component || "none"}`} disabled={f.busy}>
            <span className={row.component ? "truncate" : "text-muted-foreground"}>{row.component || "None"}</span>
          </Button>
        </PopoverTrigger>
        <PopoverContent align="start" className="w-64 p-0">
          <Command>
            <CommandInput placeholder="Find or name a component" value={text} onValueChange={setText} />
            <CommandList>
              <CommandEmpty>Type a component to use it</CommandEmpty>
              <CommandGroup>
                {known.map((c) => (
                  <CommandItem key={c} value={c} data-checked={c === row.component} onSelect={() => pick(c)}>
                    {c}
                  </CommandItem>
                ))}
                {typed && !known.includes(typed) && (
                  <CommandItem value={`${text} ${typed}`} onSelect={() => pick(typed)}>
                    <Plus /> Use “{typed}”
                  </CommandItem>
                )}
                {row.component && !typed && (
                  <CommandItem value="__none" onSelect={() => pick("")}>
                    <X /> No component
                  </CommandItem>
                )}
              </CommandGroup>
            </CommandList>
          </Command>
        </PopoverContent>
      </Popover>
      <Refused error={f.error} mine={f.mine} onRetry={() => void f.save(f.mine!)} onClear={f.clear} />
    </>
  );
}

export function EpicField({ row, meta, onRow, onOpen }: { row: Row; meta: Meta; onRow: OnRow; onOpen: (id: string) => void }) {
  const f = useField(row, "epic", onRow);
  const epics = meta.epics ?? [];
  const title = (id: string) => epics.find((e) => e.id === id)?.title ?? id;
  return (
    <>
      <div className="-my-1 -ml-3 flex items-center gap-0.5">
        <Select value={row.epic} onValueChange={(v) => void f.save(v)} disabled={f.busy}>
          <SelectTrigger size="sm" aria-label="Epic" className="min-w-0 flex-1 gap-1 bg-transparent hover:bg-muted">
            <SelectValue>
              <EpicIcon id={row.epic} /> <span className="truncate">{title(row.epic)}</span>
            </SelectValue>
          </SelectTrigger>
          <SelectContent>
            {epics.map((e) => (
              <SelectItem key={e.id} value={e.id}>
                <EpicIcon id={e.id} /> {e.title}
              </SelectItem>
            ))}
          </SelectContent>
        </Select>
        <Button size="icon-xs" variant="ghost" asChild>
          <a {...itemLink(row.epic, onOpen)} aria-label={`Open the epic ${title(row.epic)}`} title="Open the epic">
            <ArrowUpRight />
          </a>
        </Button>
      </div>
      <Refused error={f.error} mine={f.mine && title(f.mine)} onRetry={() => void f.save(f.mine!)} onClear={f.clear} />
    </>
  );
}

// Entry is one value in a list field, with a button at its end that takes it
// out: as high as the shape, and larger for a finger.
function Entry({ children, name, busy, onRemove }: { children: ReactNode; name: string; busy: boolean; onRemove: () => void }) {
  return (
    <span className="inline-flex min-h-6 max-w-full items-stretch gap-1.5 rounded-lg bg-secondary pl-2 text-xs font-medium text-secondary-foreground pointer-coarse:min-h-8">
      <span className="min-w-0 self-center py-0.5 break-words">{children}</span>
      <button
        type="button"
        disabled={busy}
        onClick={onRemove}
        aria-label={`Remove ${name}`}
        title={`Remove ${name}`}
        className="grid w-6 shrink-0 place-items-center rounded-r-lg text-muted-foreground transition-colors hover:bg-destructive/15 hover:text-destructive focus-visible:ring-2 focus-visible:ring-ring focus-visible:outline-none focus-visible:ring-inset dark:hover:bg-destructive/25 pointer-coarse:w-8"
      >
        <X aria-hidden className="size-3" />
      </button>
    </span>
  );
}

function AddButton({ label, busy }: { label: string; busy: boolean }) {
  return (
    <PopoverTrigger asChild>
      <Button size="icon-xs" variant="ghost" className="-my-0.5" aria-label={label} title={label} disabled={busy}>
        <Plus />
      </Button>
    </PopoverTrigger>
  );
}

const slug = (s: string) => s.toLowerCase().replace(/[^a-z0-9]+/g, "-").replace(/^-|-$/g, "");

export function LabelsField({ row, meta, onRow }: { row: Row; meta: Meta; onRow: OnRow }) {
  const f = useField(row, "labels", onRow);
  const [open, setOpen] = useState(false);
  const [text, setText] = useState("");
  const have = valueOf(row, "labels");
  const known = [...new Set([...(meta.labels ?? []), ...(meta.markers ?? []).map((m) => m.label)])].sort();
  const typed = slug(text);
  const toggle = (l: string) => void f.save(have.includes(l) ? have.filter((x) => x !== l) : [...have, l]);
  return (
    <>
      <div className="flex flex-wrap items-center gap-1">
        {have.map((l) => (
          <Entry key={l} name={l} busy={f.busy} onRemove={() => toggle(l)}>
            {l}
          </Entry>
        ))}
        {/* modal, or the panel's scroll lock stops the wheel in the list */}
        <Popover modal open={open} onOpenChange={(o) => (setOpen(o), setText(""))}>
          <AddButton label="Add a label" busy={f.busy} />
          <PopoverContent align="start" className="w-64 p-0">
            <Command>
              <CommandInput placeholder="Find or make a label" value={text} onValueChange={setText} />
              <CommandList>
                <CommandEmpty>Type a label to add it</CommandEmpty>
                <CommandGroup>
                  {known.map((l) => (
                    <CommandItem key={l} value={l} data-checked={have.includes(l)} disabled={f.busy} onSelect={() => toggle(l)}>
                      {l}
                    </CommandItem>
                  ))}
                  {typed && !known.includes(typed) && !have.includes(typed) && (
                    <CommandItem
                      value={`${text} ${typed}`}
                      disabled={f.busy}
                      onSelect={() => {
                        toggle(typed);
                        setText("");
                      }}
                    >
                      <Plus /> Add “{typed}”
                    </CommandItem>
                  )}
                </CommandGroup>
              </CommandList>
            </Command>
          </PopoverContent>
        </Popover>
      </div>
      <Refused error={f.error} mine={f.mine && f.mine.join(", ")} onRetry={() => void f.save(f.mine!)} onClear={f.clear} />
    </>
  );
}

function OpenItem({ id, text = id, onOpen }: { id: string; text?: string; onOpen: (id: string) => void }) {
  return (
    <button type="button" className="text-left font-medium text-primary underline-offset-4 hover:underline" onClick={() => onOpen(id)}>
      {text}
    </button>
  );
}

// ItemIds lists items by id.
export function ItemIds({ ids, onOpen }: { ids: string[]; onOpen: (id: string) => void }) {
  return (
    <span className="flex flex-wrap gap-x-2">
      {ids.map((id) => (
        <OpenItem key={id} id={id} onOpen={onOpen} />
      ))}
    </span>
  );
}

// Reference is an entry of depends or closes: the item it names opens, and a
// condition in words is only read. The server says which it is.
export function Reference({ row, entry, onOpen }: { row: Row; entry: string; onOpen: (id: string) => void }) {
  const id = row.refs?.[entry];
  return id ? <OpenItem id={id} text={entry} onOpen={onOpen} /> : <span className="min-w-0 break-words">{entry}</span>;
}

export function DependsField({ row, onRow, onOpen, onError }: { row: Row; onRow: OnRow; onOpen: (id: string) => void; onError: (msg: string) => void }) {
  const f = useField(row, "depends", onRow);
  const [open, setOpen] = useState(false);
  const [text, setText] = useState("");
  const all = useAllItems(open, onError);
  const have = valueOf(row, "depends");
  const taken = new Set([row.id, ...have.map((d) => row.refs?.[d] ?? d)]);
  const found = findItems(
    (all ?? []).filter((r) => r.epic && !taken.has(r.id)),
    text,
  );
  const add = (ref: string) => {
    setOpen(false);
    setText("");
    void f.save([...have, ref]);
  };
  const condition = text.trim();
  const isItem = (all ?? []).some((r) => r.id.toLowerCase() === condition.toLowerCase());
  return (
    <>
      <div className="flex flex-wrap items-center gap-x-2 gap-y-1">
        {have.map((d) => (
          <Entry key={d} name={d} busy={f.busy} onRemove={() => void f.save(have.filter((x) => x !== d))}>
            <Reference row={row} entry={d} onOpen={onOpen} />
          </Entry>
        ))}
        <Popover modal open={open} onOpenChange={(o) => (setOpen(o), setText(""))}>
          <AddButton label="Add a dependency" busy={f.busy} />
          <PopoverContent align="start" className="w-80 max-w-[calc(100vw-2rem)] p-0">
            <Command shouldFilter={false}>
              <CommandInput placeholder="Find a task, or type a condition" value={text} onValueChange={setText} />
              <CommandList>
                <CommandEmpty>{all ? "No task found" : "Loading"}</CommandEmpty>
                <CommandGroup>
                  {found.map((r) => (
                    <CommandItem key={r.id} value={r.id} onSelect={() => add(r.id)}>
                      <span className="shrink-0 text-xs font-medium text-muted-foreground">{r.id}</span>
                      <span className="truncate">{r.title}</span>
                    </CommandItem>
                  ))}
                  {all && condition && !isItem && !have.includes(condition) && (
                    <CommandItem value="__condition" onSelect={() => add(condition)}>
                      <Plus /> <span className="truncate">Wait on “{condition}”</span>
                    </CommandItem>
                  )}
                </CommandGroup>
              </CommandList>
            </Command>
          </PopoverContent>
        </Popover>
      </div>
      <Refused error={f.error} mine={f.mine && f.mine.join(", ")} onRetry={() => void f.save(f.mine!)} onClear={f.clear} />
    </>
  );
}
