import { ListChecks, Plus, Search } from "lucide-react";
import { Button } from "@/components/ui/button";
import { SidebarTrigger } from "@/components/ui/sidebar";
import type { Meta } from "@/lib/api";
import { AccountMenu } from "./AccountMenu";
import { Avatar } from "./Avatar";

const APPLE = /Mac|iPhone|iPad/.test(navigator.platform);

// TopBar is what every page has: search, a new task, and the account.
export function TopBar({ meta, onSearch, onCreate, onError }: { meta: Meta | null; onSearch: () => void; onCreate: () => void; onError: (msg: string) => void }) {
  return (
    <header className="z-20 flex h-13 shrink-0 items-center gap-2 border-b bg-background px-3">
      <SidebarTrigger />
      <span className="flex items-center gap-2 pr-2 font-semibold tracking-tight max-sm:hidden">
        <ListChecks aria-hidden className="size-5 text-primary" /> taskroll
      </span>
      <div className="flex min-w-0 flex-1 justify-center gap-2">
        <Button variant="outline" className="min-w-0 flex-1 justify-start font-normal text-muted-foreground sm:max-w-xl" onClick={onSearch} aria-label="Search ids and titles">
          <Search data-icon="inline-start" />
          Search
          <kbd className="ml-auto hidden font-sans text-xs sm:inline">{APPLE ? "⌘K" : "Ctrl K"}</kbd>
        </Button>
        <Button onClick={onCreate} disabled={!meta}>
          <Plus data-icon="inline-start" /> Create
        </Button>
      </div>
      <div className="grid justify-items-end sm:w-28">{meta && (meta.hosted ? <AccountMenu actor={meta.actor} onError={onError} /> : <Avatar name={meta.actor} />)}</div>
    </header>
  );
}
