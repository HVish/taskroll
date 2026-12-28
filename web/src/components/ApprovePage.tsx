import { useEffect, useState, type FormEvent } from "react";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { api, type AccessToken, type Meta } from "@/lib/api";
import { NO_FILTERS, hrefOf } from "@/lib/route";

// ApprovePage is where `taskroll login` sends the browser: the person signed
// in lets the command on this machine act as them.
export function ApprovePage() {
  const [asked] = useState(() => new URLSearchParams(window.location.search));
  const [meta, setMeta] = useState<Meta | null>(null);
  const [tokens, setTokens] = useState<AccessToken[]>([]);
  const [name, setName] = useState(asked.get("name") ?? "");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");

  useEffect(() => {
    document.title = "Approve this machine - taskroll";
    Promise.all([api.meta(), api.tokens()])
      .then(([m, t]) => {
        setMeta(m);
        setTokens(t);
      })
      .catch((e: Error) => setError(e.message));
  }, []);

  const approve = async (e: FormEvent) => {
    e.preventDefault();
    setBusy(true);
    setError("");
    try {
      const { redirect } = await api.approve({
        port: Number(asked.get("port")),
        state: asked.get("state") ?? "",
        challenge: asked.get("challenge") ?? "",
        name: name.trim(),
      });
      window.location.replace(redirect);
    } catch (err) {
      setError((err as Error).message);
      setBusy(false);
    }
  };

  const replaces = tokens.some((t) => t.name === name.trim());

  return (
    <main className="grid min-h-dvh place-items-center bg-background p-4 text-foreground">
      <form onSubmit={(e) => void approve(e)} className="grid w-full max-w-md gap-4 rounded-xl border bg-card p-6">
        <h1 className="text-lg font-semibold">Let the taskroll command use your account?</h1>
        <p className="text-sm text-muted-foreground">
          The command on this machine will read and change tasks{meta?.name ? ` in ${meta.name}` : ""}
          {meta ? (
            <>
              {" "}
              as <span className="font-medium text-foreground">{meta.actor}</span>
            </>
          ) : null}
          . Approve only if you have just run <code className="font-mono text-xs">taskroll login</code> yourself, for{" "}
          <span className="font-medium break-all text-foreground">{window.location.origin}</span>.
        </p>
        <div className="grid gap-1.5">
          <Label htmlFor="machine">Name of this machine</Label>
          <Input id="machine" maxLength={40} value={name} onChange={(e) => setName(e.target.value)} />
          <p className="text-xs text-muted-foreground">
            {replaces
              ? "You already have a token with this name. It will stop working and this one takes its place."
              : "Recorded with every change it makes. You can revoke it on the board, under Access tokens."}
          </p>
        </div>
        {error && (
          <p role="alert" className="text-sm text-destructive">
            {error}
          </p>
        )}
        <div className="flex justify-end gap-2">
          <Button type="button" variant="outline" onClick={() => window.location.assign(hrefOf({ view: "board", item: null, filters: NO_FILTERS }))}>
            Cancel
          </Button>
          <Button type="submit" disabled={busy || !meta || !name.trim()}>
            Approve
          </Button>
        </div>
      </form>
    </main>
  );
}
