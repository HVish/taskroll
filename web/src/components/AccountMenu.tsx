import { useCallback, useEffect, useState, type FormEvent } from "react";
import { Check, Copy, KeyRound, LogOut, Monitor, Moon, Pencil, Sun, Trash2, type LucideIcon } from "lucide-react";
import { DropdownMenu as DropdownMenuPrimitive } from "radix-ui";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuLabel,
  DropdownMenuRadioGroup,
  DropdownMenuRadioItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { api, type AccessToken } from "@/lib/api";
import { SIGNED_OUT_PATH } from "@/lib/route";
import { COLORS, THEMES, setColor, setTheme, storedColor, storedTheme, type Color, type Theme } from "@/lib/theme";
import { Avatar } from "./Avatar";

const day = (s?: string) => (s ? new Date(s).toLocaleDateString(undefined, { dateStyle: "medium" }) : "never");

const THEME_NAMES: Record<Theme, [string, LucideIcon]> = {
  light: ["Light", Sun],
  dark: ["Dark", Moon],
  system: ["Match system", Monitor],
};

// AccountMenu holds the theme and, on a hosted server, the name one goes by, the
// access tokens the command line signs in with, and signing out.
export function AccountMenu({ actor, hosted, onError }: { actor: string; hosted: boolean; onError: (msg: string) => void }) {
  const [open, setOpen] = useState<"name" | "tokens" | null>(null);
  const [theme, choose] = useState(storedTheme);
  const [color, chooseColor] = useState(storedColor);

  const signOut = async () => {
    try {
      await api.logout();
      window.location.assign(SIGNED_OUT_PATH);
    } catch (e) {
      onError((e as Error).message);
    }
  };

  return (
    <>
      <DropdownMenu>
        <DropdownMenuTrigger asChild>
          <button type="button" aria-label={`Account: ${actor}`} className="block rounded-full outline-none focus-visible:ring-3 focus-visible:ring-ring/50">
            <Avatar name={actor} />
          </button>
        </DropdownMenuTrigger>
        <DropdownMenuContent align="end" className="min-w-64">
          <DropdownMenuLabel className="truncate">{actor}</DropdownMenuLabel>
          <DropdownMenuSeparator />
          <DropdownMenuLabel className="text-xs text-muted-foreground">Theme</DropdownMenuLabel>
          <DropdownMenuRadioGroup
            value={theme}
            onValueChange={(v) => {
              choose(v as Theme);
              setTheme(v as Theme);
            }}
          >
            {THEMES.map((t) => {
              const [name, Icon] = THEME_NAMES[t];
              return (
                <DropdownMenuRadioItem key={t} value={t} onSelect={(e) => e.preventDefault()}>
                  <Icon /> {name}
                </DropdownMenuRadioItem>
              );
            })}
          </DropdownMenuRadioGroup>
          <DropdownMenuLabel className="text-xs text-muted-foreground">Colour</DropdownMenuLabel>
          <DropdownMenuPrimitive.RadioGroup
            value={color}
            onValueChange={(v) => {
              chooseColor(v as Color);
              setColor(v as Color);
            }}
            className="flex justify-between px-1.5 pt-0.5 pb-2"
          >
            {/* Whole pixels, or a circle is drawn a pixel higher than wide. */}
            {COLORS.map((c) => (
              <DropdownMenuPrimitive.RadioItem
                key={c}
                value={c}
                data-color={c}
                aria-label={c}
                title={c}
                onSelect={(e) => e.preventDefault()}
                className="group grid size-[30px] shrink-0 cursor-pointer place-items-center rounded-full outline-none"
              >
                <span className="swatch grid size-[22px] place-items-center rounded-full ring-offset-2 ring-offset-popover group-focus:ring-2 group-focus:ring-foreground/50">{c === color && <Check className="size-3.5" />}</span>
              </DropdownMenuPrimitive.RadioItem>
            ))}
          </DropdownMenuPrimitive.RadioGroup>
          {hosted && (
            <>
              <DropdownMenuSeparator />
              <DropdownMenuItem onSelect={() => setOpen("name")}>
                <Pencil /> Change name
              </DropdownMenuItem>
              <DropdownMenuItem onSelect={() => setOpen("tokens")}>
                <KeyRound /> Access tokens
              </DropdownMenuItem>
              <DropdownMenuItem onSelect={() => void signOut()}>
                <LogOut /> Sign out
              </DropdownMenuItem>
            </>
          )}
        </DropdownMenuContent>
      </DropdownMenu>
      <Dialog open={open !== null} onOpenChange={(o) => !o && setOpen(null)}>
        <DialogContent className="sm:max-w-lg">
          {open === "tokens" && <Tokens onError={onError} />}
          {open === "name" && <Name actor={actor} />}
        </DialogContent>
      </Dialog>
    </>
  );
}

function Name({ actor }: { actor: string }) {
  const [name, setName] = useState(actor);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");

  const save = async (e: FormEvent) => {
    e.preventDefault();
    setBusy(true);
    setError("");
    try {
      await api.rename(name.trim());
      window.location.reload(); // the name is all over the page
    } catch (err) {
      setError((err as Error).message);
      setBusy(false);
    }
  };

  return (
    <>
      <DialogHeader>
        <DialogTitle>Change name</DialogTitle>
        <DialogDescription>This is what everybody here sees. It is separate from the name you have where you sign in.</DialogDescription>
      </DialogHeader>
      <form onSubmit={(e) => void save(e)} className="flex items-end gap-2">
        <div className="grid flex-1 gap-1.5">
          <Label htmlFor="own-name">Name</Label>
          <Input id="own-name" autoComplete="name" maxLength={100} value={name} onChange={(e) => setName(e.target.value)} />
        </div>
        <Button type="submit" disabled={busy || !name.trim() || name.trim() === actor}>
          Save
        </Button>
      </form>
      {error && (
        <p role="alert" className="text-sm text-destructive">
          {error}
        </p>
      )}
    </>
  );
}

function Tokens({ onError }: { onError: (msg: string) => void }) {
  const [tokens, setTokens] = useState<AccessToken[] | null>(null);
  const [name, setName] = useState("");
  const [made, setMade] = useState<{ name: string; token: string } | null>(null);
  const [confirming, setConfirming] = useState<string | null>(null);
  const [copied, setCopied] = useState(false);
  const [error, setError] = useState("");

  const load = useCallback(() => {
    api
      .tokens()
      .then(setTokens)
      .catch((e: Error) => onError(e.message));
  }, [onError]);
  useEffect(load, [load]);

  const create = async (e: FormEvent) => {
    e.preventDefault();
    setError("");
    try {
      const t = await api.createToken(name.trim());
      setMade({ name: t.name, token: t.token });
      setCopied(false);
      setName("");
      load();
    } catch (err) {
      setError((err as Error).message);
    }
  };

  const revoke = async (t: AccessToken) => {
    if (confirming !== t.id) {
      setConfirming(t.id);
      return;
    }
    setConfirming(null);
    try {
      await api.revokeToken(t.id);
      if (made?.name === t.name) setMade(null);
      load();
    } catch (err) {
      setError((err as Error).message);
    }
  };

  const copy = async (token: string) => {
    try {
      await navigator.clipboard.writeText(token);
      setCopied(true);
    } catch {
      setError("The browser did not allow copying; select the token and copy it.");
    }
  };

  return (
    <>
      <DialogHeader>
        <DialogTitle>Access tokens</DialogTitle>
        <DialogDescription>
          Each machine or agent has a token, whose name is recorded with every change it makes. <code className="font-mono text-xs">taskroll login</code> makes its own; create one here for a machine
          without a browser.
        </DialogDescription>
      </DialogHeader>
      <form onSubmit={(e) => void create(e)} className="flex items-end gap-2">
        <div className="grid flex-1 gap-1.5">
          <Label htmlFor="token-name">Name</Label>
          <Input id="token-name" placeholder="laptop" maxLength={40} value={name} onChange={(e) => setName(e.target.value)} />
        </div>
        <Button type="submit" disabled={!name.trim()}>
          Create
        </Button>
      </form>
      {error && (
        <p role="alert" className="text-sm text-destructive">
          {error}
        </p>
      )}
      {made && (
        <div className="grid gap-2 rounded-lg border bg-muted/50 p-3 text-sm">
          <p>
            Copy <span className="font-medium">{made.name}</span> now. It is not shown again.
          </p>
          <div className="flex items-center gap-2">
            <code className="min-w-0 flex-1 font-mono text-xs break-all select-all">{made.token}</code>
            <Button size="sm" variant="outline" onClick={() => void copy(made.token)}>
              <Copy data-icon="inline-start" /> {copied ? "Copied" : "Copy"}
            </Button>
          </div>
          <p className="text-muted-foreground">
            Run <code className="font-mono text-xs">taskroll login --paste</code> on that machine and paste it there.
          </p>
        </div>
      )}
      <ul className="grid max-h-72 divide-y overflow-y-auto">
        {tokens?.map((t) => (
          <li key={t.id} className="flex items-center gap-3 py-2 text-sm">
            <div className="min-w-0 flex-1">
              <div className="truncate font-medium">{t.name}</div>
              <div className="text-xs text-muted-foreground">
                Created {day(t.created)}, last used {day(t.used)}
              </div>
            </div>
            <Button size="sm" variant={confirming === t.id ? "destructive" : "ghost"} onClick={() => void revoke(t)}>
              <Trash2 data-icon="inline-start" /> {confirming === t.id ? "Revoke now?" : "Revoke"}
            </Button>
          </li>
        ))}
        {tokens?.length === 0 && <li className="py-2 text-sm text-muted-foreground">No tokens yet.</li>}
      </ul>
    </>
  );
}
