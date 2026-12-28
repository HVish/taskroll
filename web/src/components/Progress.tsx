export const share = (n: number, total: number) => (total ? Math.round((n / total) * 100) : 0);

// Progress is what is done and, beside it, what is being worked on.
export function Progress({ name, done, active, total }: { name: string; done: number; active: number; total: number }) {
  return (
    <div
      role="progressbar"
      aria-label={`${name}: ${done} of ${total} done, ${active} in progress`}
      title={`${done} done, ${active} in progress, ${total - done - active} to do`}
      aria-valuenow={share(done, total)}
      aria-valuemin={0}
      aria-valuemax={100}
      className="flex h-2 min-w-0 flex-1 overflow-hidden rounded-full bg-foreground/10"
    >
      <span className="bg-emerald-600 transition-[width] dark:bg-emerald-500" style={{ width: `${share(done, total)}%` }} />
      <span className="bg-sky-500 transition-[width]" style={{ width: `${share(active, total)}%` }} />
    </div>
  );
}
