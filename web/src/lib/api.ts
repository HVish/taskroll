// The client for the server in internal/web. Writes carry the session token
// in a header the server requires; the token reaches the page in a meta tag,
// never in inline script.

export type Status = "todo" | "in_progress" | "in_review" | "done" | "dropped";

export interface Comment {
  date: string;
  author?: string;
  body: string;
}

export interface Row {
  id: string;
  type: string;
  status: Status;
  title: string;
  size?: string;
  size_note?: string;
  blocker?: boolean;
  depends?: string[];
  closes?: string[];
  notes?: string[];
  fields?: Record<string, string>;
  labels?: string[];
  done?: string;
  created_at?: string;
  created_by?: string;
  closed_at?: string;
  closed_by?: string;
  description?: string;
  comments?: Comment[];
  epic: string;
  ready: boolean;
  blocked_by?: string[];
  conditions?: string[];
  dependents?: string[];
  refs?: Record<string, string>; // an entry of depends or closes -> the item it names
  url?: string;
}

export interface EpicSummary {
  id: string;
  title: string;
  open: number;
  done: number;
  ready: number;
  blocked: number;
}

export interface Epic extends EpicSummary {
  active: number; // in progress or in review
  intro?: string;
}

export interface Meta {
  name?: string;
  actor: string;
  hosted?: boolean;
  statuses: Status[];
  sizes: string[] | null;
  types: string[] | null;
  labels: string[] | null;
  epics: EpicSummary[] | null;
  fields: { key: string; label: string; pattern?: string }[] | null;
  markers: { label: string; marker: string }[] | null;
  series: Record<string, string[]>;
}

export interface AccessToken {
  id: string;
  name: string;
  created: string;
  used?: string;
}

export interface NewTask {
  epic: string;
  series?: string;
  title: string;
  description?: string;
  size?: string;
  depends?: string[];
  fields?: Record<string, string>;
  labels?: string[];
  bug?: boolean;
  blocker?: boolean;
}

export interface Filters {
  status: Status | "";
  epic: string;
  type: string;
  label: string;
  size: string;
  text: string;
  ready: boolean;
  blocked: boolean;
  all: boolean;
}

// Change is an edit of one value: what the page showed when it began, which
// the server checks is still so, and what it is to become.
export interface Change<T> {
  from: T;
  to: T;
}

export interface Edit {
  epic?: Change<string>;
  title?: Change<string>;
  description?: Change<string>;
  size?: Change<string>;
  labels?: Change<string[]>;
  depends?: Change<string[]>;
}

// ApiError carries the item as it is now when an edit was refused because
// somebody else changed it first.
export class ApiError extends Error {
  constructor(
    message: string,
    readonly item?: Row,
  ) {
    super(message);
  }
}

// Every API path starts here.
const API = "/api";
const itemApi = (id: string) => "/items/" + encodeURIComponent(id);

const token = document.querySelector<HTMLMetaElement>('meta[name="taskroll-token"]')?.content ?? "";

async function call<T>(path: string, body?: unknown): Promise<T> {
  const init: RequestInit =
    body === undefined
      ? { credentials: "same-origin" }
      : {
          method: "POST",
          credentials: "same-origin",
          headers: { "Content-Type": "application/json", "X-Taskroll-Token": token },
          body: JSON.stringify(body),
        };
  const res = await fetch(API + path, init);
  const data = await res.json().catch(() => ({ error: res.statusText }));
  if (!res.ok) {
    const { error, item } = data as { error?: string; item?: Row };
    throw new ApiError(error || res.statusText, item);
  }
  return data as T;
}

export const api = {
  meta: () => call<Meta>("/meta"),
  items: (f: Filters) => {
    const q = new URLSearchParams();
    for (const k of ["status", "epic", "type", "label", "size"] as const) if (f[k]) q.set(k, f[k]);
    if (f.text.trim()) q.set("text", f.text.trim());
    if (f.ready) q.set("ready", "1");
    if (f.blocked) q.set("blocked", "1");
    if (f.all) q.set("all", "1");
    return call<Row[]>("/items?" + q.toString());
  },
  all: () => call<Row[]>("/items?all=1"),
  item: (id: string) => call<Row>(itemApi(id)),
  epics: () => call<Epic[]>("/epics"),
  setStatus: (id: string, from: Status, status: Status, on?: string) => call<Row>(itemApi(id) + "/status", { from, status, on }),
  edit: (id: string, edit: Edit) => call<Row>(itemApi(id) + "/edit", edit),
  comment: (id: string, body: string) => call<Row>(itemApi(id) + "/comments", { body }),
  addTask: (t: NewTask) => call<Row>("/tasks", t),
  // The rest exists on a hosted server only.
  logout: () => call<object>("/logout", {}),
  tokens: () => call<AccessToken[]>("/tokens"),
  createToken: (name: string) => call<AccessToken & { token: string }>("/tokens", { name }),
  approve: (a: { port: number; state: string; challenge: string; name: string }) => call<{ redirect: string }>("/approve", a),
  revokeToken: (id: string) => call<AccessToken>("/tokens/" + encodeURIComponent(id) + "/revoke", {}),
};
