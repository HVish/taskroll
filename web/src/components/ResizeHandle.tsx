import { useRef } from "react";
import type { Width } from "@/lib/prefs";
import { cn } from "@/lib/utils";

const STEP = 24;

// ResizeHandle is the divider at the edge of a part whose width can change.
// side is where that edge is: dragging away from the part makes it wider.
// The arrow keys move it too, and a double click puts it back.
export function ResizeHandle({ label, width, side, className }: { label: string; width: Width; side: "left" | "right"; className?: string }) {
  const start = useRef<{ x: number; px: number } | null>(null);
  const sign = side === "right" ? 1 : -1;
  return (
    <div
      role="separator"
      aria-orientation="vertical"
      aria-label={label}
      aria-valuenow={width.px}
      aria-valuemin={width.min}
      aria-valuemax={width.max}
      tabIndex={0}
      title="Drag to resize, double click to reset"
      onPointerDown={(e) => {
        if (e.button !== 0) return;
        e.preventDefault();
        e.currentTarget.setPointerCapture(e.pointerId);
        // What is shown can be narrower than what was chosen on a wider window.
        const part = e.currentTarget.parentElement;
        start.current = { x: e.clientX, px: part ? part.getBoundingClientRect().width : width.px };
        document.documentElement.dataset.resizing = "";
      }}
      onPointerMove={(e) => start.current && width.set(start.current.px + sign * (e.clientX - start.current.x))}
      onLostPointerCapture={() => {
        start.current = null;
        delete document.documentElement.dataset.resizing;
      }}
      onDoubleClick={width.reset}
      onKeyDown={(e) => {
        const way = e.key === "ArrowRight" ? 1 : e.key === "ArrowLeft" ? -1 : 0;
        if (!way) return;
        e.preventDefault();
        width.set(width.px + sign * way * STEP);
      }}
      className={cn("group/handle absolute inset-y-0 z-20 flex w-3 cursor-col-resize touch-none justify-center outline-none", side === "right" ? "-right-1.5" : "-left-1.5", className)}
    >
      <span className="h-full w-0.5 bg-transparent transition-colors group-hover/handle:bg-primary group-focus-visible/handle:bg-primary group-active/handle:bg-primary" />
    </div>
  );
}
