import { cn } from "@/lib/utils";

const initials = (name: string) =>
  name
    .split(/[\s._-]+/)
    .filter((w) => /^\p{L}/u.test(w))
    .slice(0, 2)
    .map((w) => w[0])
    .join("")
    .toUpperCase() || "?";

// label says more than the name where that is needed. The letters are drawn,
// because a line of text has room below it that capitals leave empty, and they
// would sit too high: half the height of a capital in Inter is 0.364 em.
export function Avatar({ name, label = name, className }: { name: string; label?: string; className?: string }) {
  return (
    <span role="img" aria-label={label} title={label} className={cn("block size-9 shrink-0 rounded-full border border-primary/35 p-[3px] text-primary-foreground", className)}>
      <svg viewBox="0 0 100 100" aria-hidden className="block size-full rounded-full bg-primary/85">
        <text x="50" y="50" dy="0.364em" textAnchor="middle" fontSize="41" className="fill-current font-semibold">
          {initials(name)}
        </text>
      </svg>
    </span>
  );
}
