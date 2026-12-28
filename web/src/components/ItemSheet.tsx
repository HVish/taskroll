import { useRef } from "react";
import { Sheet, SheetContent, SheetDescription, SheetTitle } from "@/components/ui/sheet";
import type { Go } from "@/lib/route";
import { ItemView, type ItemProps } from "./ItemView";

// ItemSheet is the item in a panel over the board, the list or the epics.
export function ItemSheet({ id, onClose, ...props }: Omit<ItemProps, "id"> & { id: string | null; onClose: () => void }) {
  const content = useRef<HTMLDivElement>(null);
  return (
    <Sheet open={id !== null} onOpenChange={(o) => !o && onClose()}>
      <SheetContent
        ref={content}
        className="gap-0 overflow-y-auto outline-none data-[side=right]:w-full data-[side=right]:sm:max-w-3xl data-[side=right]:xl:max-w-4xl"
        // The panel takes the focus, not the copy button that comes first.
        onOpenAutoFocus={(e) => {
          e.preventDefault();
          content.current?.focus();
        }}
        // Escape leaves the field being edited, not the panel around it, and
        // a click outside does not throw away text that is not saved.
        onEscapeKeyDown={(e) => {
          if (e.target instanceof Element && e.target.closest("[data-editing]")) e.preventDefault();
        }}
        onInteractOutside={(e) => {
          if (content.current?.querySelector("[data-dirty]")) e.preventDefault();
        }}
      >
        <SheetDescription className="sr-only">Details, status and comments for {id}</SheetDescription>
        {id && <ItemView {...props} id={id} heading={(title) => <SheetTitle className="pr-8 text-xl leading-snug font-semibold tracking-tight">{title}</SheetTitle>} />}
      </SheetContent>
    </Sheet>
  );
}

export function ItemPage({ go, ...props }: ItemProps & { go: Go }) {
  return (
    <div className="min-h-0 flex-1 overflow-y-auto">
      <div className="mx-auto max-w-6xl pt-3">
        <a
          href="/"
          className="mx-5 text-xs text-muted-foreground hover:underline sm:mx-7"
          onClick={(e) => {
            if (e.metaKey || e.ctrlKey || e.shiftKey) return;
            e.preventDefault();
            go({ view: "board", item: null });
          }}
        >
          Projects / {props.meta?.name || "taskroll"}
        </a>
        <ItemView {...props} heading={(title) => <h1 className="text-2xl leading-snug font-semibold tracking-tight">{title}</h1>} />
      </div>
    </div>
  );
}
