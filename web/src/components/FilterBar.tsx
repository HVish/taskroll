import { useEffect, useRef, useState } from "react";
import { ListFilter, Search, X } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import { Input } from "@/components/ui/input";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import type { Filters, Meta } from "@/lib/api";
import { NO_FILTERS } from "@/lib/route";
import { STATUS_NAMES } from "@/lib/status";
import { cn } from "@/lib/utils";

const ALL = "__all";

function FilterSelect({ label, value, options, onChange }: { label: string; value: string; options: { value: string; text: string }[]; onChange: (v: string) => void }) {
  // A link can name a value nothing has any more; show it, so it can be cleared.
  const shown = value && !options.some((o) => o.value === value) ? [...options, { value, text: value }] : options;
  return (
    <Select value={value || ALL} onValueChange={(v) => onChange(v === ALL ? "" : v)}>
      <SelectTrigger size="sm" aria-label={label} className="max-w-52 min-w-28">
        <SelectValue />
      </SelectTrigger>
      <SelectContent>
        <SelectItem value={ALL}>{label}</SelectItem>
        {shown.map((o) => (
          <SelectItem key={o.value} value={o.value}>
            {o.text}
          </SelectItem>
        ))}
      </SelectContent>
    </Select>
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
    <div className="relative w-full sm:w-56">
      <Search className="pointer-events-none absolute top-1/2 left-2.5 size-3.5 -translate-y-1/2 text-muted-foreground" />
      <Input
        type="search"
        aria-label="Filter by text"
        placeholder="Filter by text"
        className="h-7 pl-8"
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
  onChange: (f: Filters, replace?: boolean) => void;
}

export function FilterBar({ meta, filters, onChange }: Props) {
  const [open, setOpen] = useState(false); // on a phone, where the choices fold away
  const set = <K extends keyof Filters>(k: K, v: Filters[K]) => onChange({ ...filters, [k]: v });
  const list = (xs: string[] | null) => (xs ?? []).map((x) => ({ value: x, text: x }));
  const chosen = Object.entries(filters).filter(([k, v]) => k !== "text" && v).length;
  return (
    <div className="flex w-full flex-wrap items-center gap-2 md:w-auto">
      <div className="flex w-full items-center gap-2 sm:w-auto">
        <TextFilter value={filters.text} onChange={(v) => onChange({ ...filters, text: v }, true)} />
        <Button variant="outline" size="sm" className="md:hidden" aria-expanded={open} onClick={() => setOpen(!open)}>
          <ListFilter data-icon="inline-start" /> Filters{chosen > 0 && ` (${chosen})`}
        </Button>
      </div>
      <div className={cn("flex-wrap items-center gap-2 md:flex", open ? "flex" : "hidden")}>
        <FilterSelect label="Any status" value={filters.status} options={meta.statuses.map((s) => ({ value: s, text: STATUS_NAMES[s] }))} onChange={(v) => set("status", v as Filters["status"])} />
        <FilterSelect label="All epics" value={filters.epic} options={(meta.epics ?? []).map((e) => ({ value: e.id, text: e.title }))} onChange={(v) => set("epic", v)} />
        <FilterSelect label="Any type" value={filters.type} options={list(meta.types)} onChange={(v) => set("type", v)} />
        <FilterSelect label="Any label" value={filters.label} options={list(meta.labels)} onChange={(v) => set("label", v)} />
        <FilterSelect label="Any size" value={filters.size} options={list(meta.sizes)} onChange={(v) => set("size", v)} />
        <div className="ml-1 flex flex-wrap items-center gap-x-4 gap-y-1 text-sm">
          <label htmlFor="f-ready" className="flex items-center gap-2">
            <Checkbox id="f-ready" checked={filters.ready} onCheckedChange={(v) => set("ready", v === true)} /> Ready
          </label>
          <label htmlFor="f-blocked" className="flex items-center gap-2">
            <Checkbox id="f-blocked" checked={filters.blocked} onCheckedChange={(v) => set("blocked", v === true)} /> Blocked
          </label>
          <label htmlFor="f-show-done" className="flex items-center gap-2">
            <Checkbox id="f-show-done" checked={filters.all} onCheckedChange={(v) => set("all", v === true)} /> Show all done
          </label>
        </div>
      </div>
      {(chosen > 0 || filters.text) && (
        <Button variant="ghost" size="sm" onClick={() => onChange(NO_FILTERS)}>
          <X data-icon="inline-start" /> Clear
        </Button>
      )}
    </div>
  );
}
