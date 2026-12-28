import { cn } from "@/lib/utils";

const initials = (name: string) =>
  name
    .split(/[\s._-]+/)
    .filter((w) => /^\p{L}/u.test(w))
    .slice(0, 2)
    .map((w) => w[0])
    .join("") || "?";

// label says more than the name where that is needed.
export function Avatar({ name, label = name, className }: { name: string; label?: string; className?: string }) {
  return (
    <span role="img" aria-label={label} title={label} className={cn("grid size-7 shrink-0 place-items-center rounded-full bg-primary/85 text-[0.6875rem] font-semibold text-primary-foreground uppercase", className)}>
      {initials(name)}
    </span>
  );
}
