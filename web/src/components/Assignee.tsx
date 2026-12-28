import { useState, type ReactNode } from "react";
import { UserRound, UserRoundX } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Command, CommandEmpty, CommandGroup, CommandInput, CommandItem, CommandList } from "@/components/ui/command";
import { Popover, PopoverContent, PopoverTrigger } from "@/components/ui/popover";
import type { Meta, Person, Row } from "@/lib/api";
import { useField } from "@/lib/edit";
import { cn } from "@/lib/utils";
import { Avatar } from "./Avatar";
import { Refused, type OnRow } from "./fields";

// choosable is who can be given a task; the others only still have some.
export const choosable = (meta: Meta): Person[] => (meta.people ?? []).filter((p) => !p.gone);

export const personText = (p: Person) => p.name + (p.gone ? " (no access)" : "");

// AssigneeAvatar is who a task is for, where there is no room for the name.
export function AssigneeAvatar({ row, className }: { row: Row; className?: string }) {
  if (!row.assignee) return null;
  return <Avatar name={row.assignee.name} label={`Assigned to ${personText(row.assignee)}`} className={cn("size-5 text-[0.5625rem]", row.assignee.gone && "opacity-50", className)} />;
}

export function PersonName({ person }: { person?: Person }) {
  if (!person) return <span className="text-muted-foreground">Unassigned</span>;
  return (
    <span className="flex min-w-0 items-center gap-1.5" title={personText(person)}>
      <Avatar name={person.name} className={cn("size-5 text-[0.5625rem]", person.gone && "opacity-50")} />
      <span className="truncate">{person.name}</span>
      {person.gone && <span className="shrink-0 text-xs text-muted-foreground">no access</span>}
    </span>
  );
}

interface PickerProps {
  meta: Meta;
  value: string; // a handle, "" for nobody
  onPick: (id: string) => void;
  children: ReactNode; // the button that opens it
}

export function AssigneePicker({ meta, value, onPick, children }: PickerProps) {
  const [open, setOpen] = useState(false);
  const people = choosable(meta);
  const me = people.find((p) => p.id === meta.me);
  const pick = (id: string) => {
    setOpen(false);
    if (id !== value) onPick(id);
  };
  return (
    // modal, or the panel's scroll lock stops the wheel in the list
    <Popover modal open={open} onOpenChange={setOpen}>
      <PopoverTrigger asChild>{children}</PopoverTrigger>
      <PopoverContent align="start" className="w-64 p-0">
        <Command>
          <CommandInput placeholder="Find a person" />
          <CommandList>
            <CommandEmpty>Nobody of that name has signed in</CommandEmpty>
            <CommandGroup>
              {me && me.id !== value && (
                <CommandItem value="Assign to me" onSelect={() => pick(me.id!)}>
                  <UserRound /> Assign to me
                </CommandItem>
              )}
              <CommandItem value="Unassigned" data-checked={!value} onSelect={() => pick("")}>
                <UserRoundX /> Unassigned
              </CommandItem>
            </CommandGroup>
            {people.length > 0 && (
              <CommandGroup heading="People">
                {people.map((p) => (
                  <CommandItem key={p.id} value={`${p.name} ${p.id}`} data-checked={p.id === value} onSelect={() => pick(p.id!)}>
                    <PersonName person={p} />
                  </CommandItem>
                ))}
              </CommandGroup>
            )}
          </CommandList>
        </Command>
      </PopoverContent>
    </Popover>
  );
}

export function AssigneeField({ row, meta, onRow }: { row: Row; meta: Meta; onRow: OnRow }) {
  const f = useField(row, "assignee", onRow);
  const mine = f.mine === null ? null : ((meta.people ?? []).find((p) => p.id === f.mine)?.name ?? f.mine);
  return (
    <>
      <AssigneePicker meta={meta} value={row.assignee?.id ?? ""} onPick={(id) => void f.save(id)}>
        <Button size="sm" variant="ghost" className="-my-1 -ml-3 max-w-[calc(100%+0.75rem)] font-normal" aria-label={`Assignee: ${row.assignee ? personText(row.assignee) : "none"}`} disabled={f.busy}>
          <PersonName person={row.assignee} />
        </Button>
      </AssigneePicker>
      <Refused error={f.error} mine={mine} onRetry={() => void f.save(f.mine!)} onClear={f.clear} />
    </>
  );
}
