import { useEffect, useState } from "react";
import { Command, CommandDialog, CommandEmpty, CommandGroup, CommandInput, CommandItem, CommandList } from "@/components/ui/command";
import { findItems, useSearchItems } from "@/lib/items";
import { EpicIcon } from "@/lib/epics";
import { StatusLozenge, TypeIcon } from "./StatusIcon";

// SearchDialog finds any item by its id or title, whatever the filters say.
export function SearchDialog({ open, onOpenChange, onOpen, onError }: { open: boolean; onOpenChange: (open: boolean) => void; onOpen: (id: string) => void; onError: (msg: string) => void }) {
  const [text, setText] = useState("");
  const all = useSearchItems(open, onError);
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
                {r.type === "epic" ? <EpicIcon id={r.id} /> : <TypeIcon type={r.type} />}
                <span className="shrink-0 text-xs font-medium text-muted-foreground">{r.id}</span>
                <span className="min-w-0 flex-1 truncate">{r.title}</span>
                {r.type === "epic" ? <span className="text-xs text-muted-foreground">Epic</span> : <StatusLozenge status={r.status} />}
              </CommandItem>
            ))}
          </CommandGroup>
        </CommandList>
      </Command>
    </CommandDialog>
  );
}
