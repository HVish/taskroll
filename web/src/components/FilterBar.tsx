import { useEffect, useRef, useState, type ReactNode } from "react";
import { CircleCheck, ListFilter, Lock, Search, UserRound, X, Zap } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import type { Filters, Meta } from "@/lib/api";
import { NO_FILTERS } from "@/lib/route";
import { STATUS_NAMES } from "@/lib/status";
import { cn } from "@/lib/utils";
import { personText } from "./Assignee";

const ALL = "__all";

function FilterSelect({ label, value, options, onChange }: { label: string; value: string; options: { value: string; text: string }[]; onChange: (v: string) => void }) {
  // A link can name a value nothing has any more; show it, so it can be cleared.
  const shown = value && !options.some((o) => o.value === value) ? [...options, { value, text: value }] : options;
  return (
    <Select value={value || ALL} onValueChange={(v) => onChange(v === ALL ? "" : v)}>
      <SelectTrigger aria-label={label} className={cn("max-w-44 border-border bg-card font-medium", value ? "border-primary/40 bg-primary/8 text-primary" : "text-muted-foreground")}>
        <SelectValue>{value ? shown.find((o) => o.value === value)?.text : label}</SelectValue>
      </SelectTrigger>
      <SelectContent>
        <SelectItem value={ALL}>Any {label.toLowerCase()}</SelectItem>
        {shown.map((o) => (
          <SelectItem key={o.value} value={o.value}>
            {o.text}
          </SelectItem>
        ))}
      </SelectContent>
    </Select>
  );
}

function Toggle({ on, onChange, children }: { on: boolean; onChange: (on: boolean) => void; children: ReactNode }) {
  return (
    <Button
      variant="outline"
      aria-pressed={on}
      onClick={() => onChange(!on)}
      className={cn("bg-card", on ? "border-primary/40 bg-primary/8 text-primary hover:bg-primary/12 hover:text-primary" : "text-muted-foreground")}
    >
      {children}
    </Button>
  );
}

// TextFilter holds what is typed until the typing pauses: each change of the
// address reloads the items.
function TextFilter({ value, onChange }: { value: string; onChange: (v: string) => void }) {
  const [text, setText] = useState(value);
  const timer = useRef<number | undefined>(undefined);
  const latest = useRef(onChange);
  latest.current = onChange;
  useEffect(() => {
    window.clearTimeout(timer.current);
    setText(value);
  }, [value]);
  useEffect(() => () => window.clearTimeout(timer.current), []);
  return (
    <div className="relative w-full sm:w-48">
      <Search className="pointer-events-none absolute top-1/2 left-2.5 size-3.5 -translate-y-1/2 text-muted-foreground" />
      <Input
        type="search"
        aria-label="Filter by text"
        placeholder="Filter by text"
        className="h-8 border-border bg-card pl-8"
        value={text}
        onChange={(e) => {
          const next = e.target.value;
          setText(next);
          window.clearTimeout(timer.current);
          timer.current = window.setTimeout(() => latest.current(next), 250);
        }}
      />
    </div>
  );
}

interface Props {
  meta: Meta;
  filters: Filters;
  count?: number;
  onChange: (f: Filters, replace?: boolean) => void;
}

export function FilterBar({ meta, filters, count, onChange }: Props) {
  const [open, setOpen] = useState(false); // on a phone, where the choices fold away
  const set = <K extends keyof Filters>(k: K, v: Filters[K]) => onChange({ ...filters, [k]: v });
  const list = (xs: string[] | null) => (xs ?? []).map((x) => ({ value: x, text: x }));
  // Whoever asks can be named as "me" or by their own handle.
  const mine = filters.assignee === "me" || (!!meta.me && filters.assignee === meta.me);
  const chosen = Object.entries(filters).filter(([k, v]) => k !== "text" && v).length;
  return (
    <div className="flex w-full flex-wrap items-center gap-2 ">
      <div className="flex w-full items-center gap-2 sm:w-auto">
        <TextFilter value={filters.text} onChange={(v) => onChange({ ...filters, text: v }, true)} />
        <Button variant="outline" className="md:hidden" aria-expanded={open} onClick={() => setOpen(!open)}>
          <ListFilter data-icon="inline-start" /> Filters{chosen > 0 && ` (${chosen})`}
        </Button>
      </div>
      <div className={cn("flex-wrap items-center gap-2 md:contents", open ? "flex" : "hidden")}>
        <FilterSelect label="Status" value={filters.status} options={meta.statuses.map((s) => ({ value: s, text: STATUS_NAMES[s] }))} onChange={(v) => set("status", v as Filters["status"])} />
        <FilterSelect label="Epic" value={filters.epic} options={(meta.epics ?? []).map((e) => ({ value: e.id, text: meta.hosted && !meta.project ? `${e.title} (${e.project})` : e.title }))} onChange={(v) => set("epic", v)} />
        <FilterSelect label="Type" value={filters.type} options={list(meta.types)} onChange={(v) => set("type", v)} />
        <FilterSelect label="Label" value={filters.label} options={list(meta.labels)} onChange={(v) => set("label", v)} />
        {((meta.components ?? []).length > 0 || filters.component) && (
          <FilterSelect label="Component" value={filters.component} options={list(meta.components ?? [])} onChange={(v) => set("component", v)} />
        )}
        <FilterSelect label="Size" value={filters.size} options={list(meta.sizes)} onChange={(v) => set("size", v)} />
        {meta.hosted && (
          <>
            <FilterSelect
              label="Assignee"
              value={mine ? (meta.me ?? "me") : filters.assignee}
              options={[{ value: "none", text: "Unassigned" }, ...(meta.people ?? []).map((p) => ({ value: p.id!, text: personText(p) }))]}
              onChange={(v) => set("assignee", v)}
            />
            <Toggle on={mine} onChange={(v) => set("assignee", v ? "me" : "")}>
              <UserRound data-icon="inline-start" /> Only mine
            </Toggle>
          </>
        )}
        <Toggle on={filters.ready} onChange={(v) => set("ready", v)}>
          <Zap data-icon="inline-start" /> Ready
        </Toggle>
        <Toggle on={filters.blocked} onChange={(v) => set("blocked", v)}>
          <Lock data-icon="inline-start" /> Blocked
        </Toggle>
        <Toggle on={filters.all} onChange={(v) => set("all", v)}>
          <CircleCheck data-icon="inline-start" /> All done
        </Toggle>
      </div>
      {(chosen > 0 || filters.text) && (
        <Button variant="ghost" onClick={() => onChange(NO_FILTERS)}>
          <X data-icon="inline-start" /> Clear
        </Button>
      )}
      {count !== undefined && <span className="ml-auto text-xs text-muted-foreground tabular-nums">{count === 1 ? "1 item" : `${count} items`}</span>}
    </div>
  );
}
