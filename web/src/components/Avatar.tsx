import { cn } from "@/lib/utils";

const initials = (name: string) =>
  name
    .split(/[\s._-]+/)
    .filter((w) => /^\p{L}/u.test(w))
    .slice(0, 2)
    .map((w) => w[0])
    .join("")
    .toUpperCase() || "?";

// label says more than the name where that is needed. It is one drawing: a
// browser puts each box on whole pixels by itself, so a border and what is in it
// would not share a centre. Half the height of a capital in Inter is 0.364 em.
export function Avatar({ name, label = name, className }: { name: string; label?: string; className?: string }) {
  return (
    <svg viewBox="0 0 100 100" role="img" aria-label={label} className={cn("block size-9 shrink-0 text-primary-foreground", className)}>
      <title>{label}</title>
      <circle cx="50" cy="50" r="47.5" strokeWidth="3.5" className="fill-none stroke-primary/40" />
      <circle cx="50" cy="50" r="39" className="fill-primary/85" />
      <text x="50" y="50" dy="0.364em" textAnchor="middle" fontSize="33" className="fill-current font-semibold select-none">
        {initials(name)}
      </text>
    </svg>
  );
}
