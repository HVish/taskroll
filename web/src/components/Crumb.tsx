import type { ComponentProps } from "react";
import { cn } from "@/lib/utils";

// Crumb is one step of the way to an item or a view. It is a real link, so a
// new tab and copying the address work.
export function Crumb({ className, ...props }: ComponentProps<"a">) {
  return <a {...props} className={cn("rounded-sm underline-offset-2 outline-none hover:text-foreground hover:underline focus-visible:text-foreground focus-visible:ring-2 focus-visible:ring-ring", className)} />;
}
