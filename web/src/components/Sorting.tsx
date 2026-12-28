import { useCallback, useEffect, useRef, useState, type KeyboardEvent, type PointerEvent } from "react";
import { ArrowDown, ArrowDownToLine, ArrowUp, ArrowUpToLine, GripVertical } from "lucide-react";
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuTrigger } from "@/components/ui/dropdown-menu";
import { api, type Place } from "@/lib/api";
import { cn } from "@/lib/utils";

interface Options {
  ids: string[]; // as they are shown
  lane?: (id: string) => string; // only those of one lane are sorted among one another
  apply: (ids: string[]) => void; // shows them in another order, before the server has it
  onSettled: () => void; // the server has answered for every move
  onError: (msg: string) => void;
}

const EDGE = 40; // how near the edge of a list a drag scrolls it

const scrollerOf = (el: Element) => {
  for (let p = el.parentElement; p; p = p.parentElement) if (p.scrollHeight > p.clientHeight && /auto|scroll/.test(getComputedStyle(p).overflowY)) return p;
  return null;
};

// useSorting lets people put the rows of a list in another order: by the
// handle of a row, which drags it, has a menu, and takes Alt with the arrow
// keys. A row is an element with data-sort, its id, in one with data-sorting.
//
// A move names the neighbours by id, and the server finds the place. Moves
// are sent one after the other, because each counts on the one before.
export function useSorting(options: Options) {
  const now = useRef(options);
  now.current = options;
  const [drag, setDrag] = useState<{ id: string; at: number } | null>(null); // at is a place among the others of the lane
  const [said, setSaid] = useState("");
  const pending = useRef(0);
  const queue = useRef(Promise.resolve());

  const others = (id: string) => {
    const { ids, lane } = now.current;
    return ids.filter((x) => x !== id && (!lane || lane(x) === lane(id)));
  };
  const indexOf = (id: string) => {
    const { ids, lane } = now.current;
    return ids.filter((x) => !lane || lane(x) === lane(id)).indexOf(id);
  };

  const move = useCallback((id: string, at: number, edge?: Place) => {
    const { ids, apply } = now.current;
    const rest = others(id);
    if (at < 0 || at > rest.length || at === indexOf(id)) return;
    const next = ids.filter((x) => x !== id);
    next.splice(at < rest.length ? next.indexOf(rest[at]) : next.indexOf(rest[at - 1]) + 1, 0, id);
    apply(next);
    setSaid(`${id} is number ${at + 1} of ${rest.length + 1}`);
    pending.current++;
    queue.current = queue.current.then(async () => {
      let refused = "";
      try {
        await api.reorder(id, edge ?? { after: rest[at - 1], before: rest[at] });
      } catch (e) {
        refused = (e as Error).message;
      }
      pending.current--;
      if (refused) {
        now.current.apply(ids);
        setSaid(`${id} was not moved: ${refused}`);
        now.current.onError(refused);
      }
      if (pending.current === 0) now.current.onSettled();
    });
  }, []);

  // The row keeps its handle, but a browser takes the focus from what moves.
  const byKey = (id: string, at: number, edge?: Place) => {
    move(id, at, edge);
    window.setTimeout(() => {
      const handle = document.querySelector<HTMLElement>(`[data-sort-handle="${CSS.escape(id)}"]`);
      handle?.focus({ preventScroll: true });
      handle?.closest("[data-sort]")?.scrollIntoView({ block: "nearest" });
    });
  };

  return {
    move,
    byKey,
    indexOf,
    count: (id: string) => others(id).length + 1,
    drag,
    setDrag,
    others,
    said,
    pending,
  };
}

type Sorting = ReturnType<typeof useSorting>;

// SortHandle is what a row is sorted by.
export function SortHandle({ id, sorting, className }: { id: string; sorting: Sorting; className?: string }) {
  const { move, byKey, indexOf, count, setDrag, others } = sorting;
  const [open, setOpen] = useState(false);
  // The drag in progress; moved once the pointer has gone far enough to mean it.
  const held = useRef<{ y: number; from: number; moved: boolean; at: number; frame: number } | null>(null);
  const dragged = useRef(false); // the click that ends a drag opens no menu
  const at = indexOf(id);
  const last = count(id) - 1;

  const stop = (commit: boolean) => {
    const h = held.current;
    if (!h) return;
    held.current = null;
    cancelAnimationFrame(h.frame);
    delete document.documentElement.dataset.sorting;
    setDrag(null);
    if (commit && h.moved) move(id, h.at);
  };
  const cancel = useRef(stop);
  cancel.current = stop;
  useEffect(() => () => cancel.current(false), []);
  useEffect(() => {
    // Before the dialog the list may be in takes the key and closes.
    const onKey = (e: globalThis.KeyboardEvent) => {
      if (e.key !== "Escape" || !held.current) return;
      e.preventDefault();
      e.stopPropagation();
      cancel.current(false);
    };
    window.addEventListener("keydown", onKey, true);
    return () => window.removeEventListener("keydown", onKey, true);
  }, []);

  const onPointerDown = (e: PointerEvent<HTMLButtonElement>) => {
    e.preventDefault(); // else the menu opens before it can be a drag
    if (e.button !== 0) return;
    dragged.current = false;
    e.currentTarget.focus({ preventScroll: true });
    e.currentTarget.setPointerCapture(e.pointerId);
    held.current = { y: e.clientY, from: e.clientY, moved: false, at, frame: 0 };
  };
  const onPointerMove = (e: PointerEvent<HTMLButtonElement>) => {
    const h = held.current;
    if (!h) return;
    h.y = e.clientY;
    if (h.moved || Math.abs(h.y - h.from) < 5) return;
    h.moved = dragged.current = true;
    document.documentElement.dataset.sorting = "";
    const list = e.currentTarget.closest("[data-sorting]");
    const scroller = list && scrollerOf(e.currentTarget);
    // By frame rather than by event: at the edge the list goes on scrolling
    // under a pointer that rests.
    const follow = () => {
      if (!held.current || !list) return;
      if (scroller) {
        const box = scroller.getBoundingClientRect();
        if (h.y < box.top + EDGE) scroller.scrollTop -= 8;
        else if (h.y > box.bottom - EDGE) scroller.scrollTop += 8;
      }
      const middles = others(id).map((x) => {
        const box = list.querySelector(`[data-sort="${CSS.escape(x)}"]`)?.getBoundingClientRect();
        return box ? box.top + box.height / 2 : 0;
      });
      const place = middles.filter((y) => y < h.y).length;
      if (place !== h.at || h.frame === 0) setDrag({ id, at: place });
      h.at = place;
      h.frame = requestAnimationFrame(follow);
    };
    follow();
  };
  const onKeyDown = (e: KeyboardEvent) => {
    const way = e.key === "ArrowUp" ? -1 : e.key === "ArrowDown" ? 1 : 0;
    if (!e.altKey || !way) return;
    e.preventDefault();
    byKey(id, at + way);
  };

  if (last < 1) return <span aria-hidden className={className} />;
  return (
    <DropdownMenu open={open} onOpenChange={setOpen}>
      <DropdownMenuTrigger asChild>
        <button
          type="button"
          data-sort-handle={id}
          aria-label={`Sort ${id}, ${at + 1} of ${last + 1}`}
          aria-keyshortcuts="Alt+ArrowUp Alt+ArrowDown"
          title="Drag to sort, click for a menu, or use Alt and the arrow keys"
          onPointerDown={onPointerDown}
          onPointerMove={onPointerMove}
          onPointerUp={() => stop(true)}
          onPointerCancel={() => stop(false)}
          onKeyDown={onKeyDown}
          onClick={() => {
            if (!dragged.current) setOpen(true);
            dragged.current = false;
          }}
          className={cn(
            "z-10 flex h-7 w-5 cursor-grab touch-none items-center justify-center rounded-md text-muted-foreground opacity-0 outline-none group-hover/row:opacity-100 hover:bg-foreground/8 focus-visible:opacity-100 focus-visible:ring-2 focus-visible:ring-ring data-[state=open]:opacity-100 pointer-coarse:opacity-100",
            className,
          )}
        >
          <GripVertical aria-hidden className="size-4" />
        </button>
      </DropdownMenuTrigger>
      <DropdownMenuContent className="min-w-44">
        <DropdownMenuItem disabled={at === 0} onSelect={() => byKey(id, at - 1)}>
          <ArrowUp /> Move up
        </DropdownMenuItem>
        <DropdownMenuItem disabled={at === last} onSelect={() => byKey(id, at + 1)}>
          <ArrowDown /> Move down
        </DropdownMenuItem>
        <DropdownMenuItem disabled={at === 0} onSelect={() => byKey(id, 0, { first: true })}>
          <ArrowUpToLine /> To top
        </DropdownMenuItem>
        <DropdownMenuItem disabled={at === last} onSelect={() => byKey(id, last, { last: true })}>
          <ArrowDownToLine /> To bottom
        </DropdownMenuItem>
      </DropdownMenuContent>
    </DropdownMenu>
  );
}

// DropLine shows in a row where the one that is dragged would go. At either end
// it stays within the row, because the list cuts off what is outside.
export function DropLine({ id, sorting: { drag, others, indexOf } }: { id: string; sorting: Sorting }) {
  if (!drag || drag.id === id || drag.at === indexOf(drag.id)) return null;
  const rest = others(drag.id);
  const above = rest[drag.at] === id;
  if (!above && !(drag.at === rest.length && rest[rest.length - 1] === id)) return null;
  return <span aria-hidden data-drop-line className={cn("pointer-events-none absolute inset-x-0 z-20 h-0.5 bg-primary", above ? (drag.at === 0 ? "top-0" : "-top-px") : "bottom-0")} />;
}

// SortSaid tells a screen reader what a move did.
export function SortSaid({ sorting }: { sorting: Sorting }) {
  return (
    <p role="status" aria-live="polite" className="sr-only">
      {sorting.said}
    </p>
  );
}
