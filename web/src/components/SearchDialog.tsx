import { useEffect, useState } from "react";
import { Command, CommandDialog, CommandEmpty, CommandGroup, CommandInput, CommandItem, CommandList } from "@/components/ui/command";
import { findItems, useAllItems } from "@/lib/items";
import { STATUS_DOT, STATUS_NAMES } from "@/lib/status";
import { cn } from "@/lib/utils";

// SearchDialog finds any item by its id or title, whatever the filters say.
export function SearchDialog({ open, onOpenChange, onOpen, onError }: { open: boolean; onOpenChange: (open: boolean) => void; onOpen: (id: string) => void; onError: (msg: string) => void }) {
  const [text, setText] = useState("");
  const all = useAllItems(open, onError);
  useEffect(() => {
    if (!open) setText("");
  }, [open]);
  const found = findItems(all ?? [], text);
  return (
    <CommandDialog open={open} onOpenChange={onOpenChange} title="Search" description="Find an item by its id or title" className="top-[15%] sm:max-w-xl">
      <Command shouldFilter={false}>
        <CommandInput placeholder="Search ids and titles" value={text} onValueChange={setText} />
        <CommandList className="max-h-[60vh]">
          <CommandEmpty>{all ? "Nothing found" : "Loading"}</CommandEmpty>
          <CommandGroup>
            {found.map((r) => (
              <CommandItem
                key={r.id}
                value={r.id}
                onSelect={() => {
                  onOpenChange(false);
                  onOpen(r.id);
                }}
              >
                <span role="img" aria-label={STATUS_NAMES[r.status]} title={STATUS_NAMES[r.status]} className={cn("size-2 shrink-0 rounded-full", STATUS_DOT[r.status])} />
                <span className="shrink-0 font-mono text-xs text-muted-foreground">{r.id}</span>
                <span className="truncate">{r.title}</span>
              </CommandItem>
            ))}
          </CommandGroup>
        </CommandList>
      </Command>
    </CommandDialog>
  );
}
