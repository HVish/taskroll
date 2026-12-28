import { useRef, type ReactNode } from "react";
import { AppWindow, Check, Maximize2, PanelRight, X, type LucideIcon } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent, DialogDescription, DialogTitle } from "@/components/ui/dialog";
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuLabel, DropdownMenuTrigger } from "@/components/ui/dropdown-menu";
import type { Width } from "@/lib/prefs";
import { ALL } from "@/lib/api";
import { boardOf, routeLink, type Route } from "@/lib/route";
import { Crumb } from "./Crumb";
import { ItemView, type ItemProps } from "./ItemView";
import { ResizeHandle } from "./ResizeHandle";

// An item is shown in a dialog over the view, in a panel beside it, or on a
// page of its own. The choice between the first two is remembered.
export const FRAMES = ["dialog", "panel"] as const;
export type Frame = (typeof FRAMES)[number] | "page";

const NAMES: Record<Frame, [string, LucideIcon]> = {
  dialog: ["Dialog", AppWindow],
  panel: ["Side panel", PanelRight],
  page: ["Full page", Maximize2],
};

type FrameProps = Omit<ItemProps, "controls"> & { onFrame: (f: Frame) => void; wide: boolean };

function Controls({ frame, wide, onFrame, onClose }: { frame: Frame; wide: boolean; onFrame: (f: Frame) => void; onClose?: () => void }) {
  const [, Current] = NAMES[frame];
  return (
    <>
      <DropdownMenu>
        <DropdownMenuTrigger asChild>
          <Button variant="ghost" size="icon" aria-label="Change how items open" title="Change how items open">
            <Current />
          </Button>
        </DropdownMenuTrigger>
        <DropdownMenuContent align="end" className="min-w-44">
          <DropdownMenuLabel className="text-xs text-muted-foreground">Open as</DropdownMenuLabel>
          {(Object.keys(NAMES) as Frame[])
            .filter((f) => wide || f !== "panel") // a phone has no room beside the view
            .map((f) => {
              const [name, Icon] = NAMES[f];
              return (
                <DropdownMenuItem key={f} aria-current={f === frame || undefined} onSelect={() => f !== frame && onFrame(f)}>
                  <Icon /> {name} {f === frame && <Check className="ml-auto" />}
                </DropdownMenuItem>
              );
            })}
        </DropdownMenuContent>
      </DropdownMenu>
      {onClose && (
        <Button variant="ghost" size="icon" aria-label="Close" title="Close" onClick={onClose}>
          <X />
        </Button>
      )}
    </>
  );
}

export function ItemDialog({ id, onClose, onFrame, wide, ...props }: Omit<FrameProps, "id"> & { id: string | null; onClose: () => void }) {
  const content = useRef<HTMLDivElement>(null);
  return (
    <Dialog open={id !== null} onOpenChange={(o) => !o && onClose()}>
      <DialogContent
        ref={content}
        showCloseButton={false}
        className="flex h-[88dvh] flex-col gap-0 overflow-hidden p-0 max-sm:h-dvh max-sm:max-w-none max-sm:rounded-none sm:max-w-[min(72rem,calc(100%-3rem))]"
        // The dialog takes the focus, not the copy button that comes first.
        onOpenAutoFocus={(e) => {
          e.preventDefault();
          content.current?.focus();
        }}
        // Escape leaves the field being edited, not the dialog around it.
        onEscapeKeyDown={(e) => {
          if (e.target instanceof Element && e.target.closest("[data-editing]")) e.preventDefault();
        }}
      >
        <DialogDescription className="sr-only">Details, status and comments for {id}</DialogDescription>
        {id && (
          <ItemView
            {...props}
            id={id}
            controls={<Controls frame="dialog" wide={wide} onFrame={onFrame} onClose={onClose} />}
            heading={(title) => <DialogTitle className="text-xl leading-snug font-semibold tracking-tight">{title}</DialogTitle>}
          />
        )}
      </DialogContent>
    </Dialog>
  );
}

const heading = (title: ReactNode) => <h2 className="text-xl leading-snug font-semibold tracking-tight">{title}</h2>;

export function ItemPanel({ width, onClose, onFrame, wide, ...props }: FrameProps & { width: Width; onClose: () => void }) {
  return (
    <aside aria-label={`Item ${props.id}`} style={{ width: width.px }} className="relative flex max-w-[65%] shrink-0 flex-col border-l bg-background">
      <ResizeHandle label="Panel width" width={width} side="left" />
      <ItemView {...props} controls={<Controls frame="panel" wide={wide} onFrame={onFrame} onClose={onClose} />} heading={heading} />
    </aside>
  );
}

export function ItemPage({ back, onFrame, wide, ...props }: FrameProps & { back: Route }) {
  return (
    <div className="mx-auto flex min-h-0 w-full max-w-7xl flex-1 flex-col pt-3">
      <nav aria-label="Breadcrumb" className="mx-5 text-xs text-muted-foreground sm:mx-7">
        <Crumb {...routeLink(boardOf(props.meta?.hosted ? ALL : ""), props.go)}>Projects</Crumb>
        {(props.meta?.name || !props.meta?.hosted) && (
          <>
            {" / "}
            <Crumb {...routeLink(back, props.go)}>{props.meta?.name || "taskroll"}</Crumb>
          </>
        )}
      </nav>
      <ItemView {...props} placed controls={<Controls frame="page" wide={wide} onFrame={onFrame} />} heading={(title) => <h1 className="text-2xl leading-snug font-semibold tracking-tight">{title}</h1>} />
    </div>
  );
}
