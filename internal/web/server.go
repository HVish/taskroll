// Package web is the tracker's web UI: a board, a list and the epics, over the
// same records the CLI writes. Server is the local one, for one person on their own
// machine; Hosted serves the same UI to several people (see hosted.go).
//
// The local one is a server on the loopback interface that can change files in a
// repository, so every web page the person visits can try to reach it. The
// defences are layered, and each one alone stops a class of attack:
//
//   - It listens on 127.0.0.1 only, and refuses a request whose Host is not
//     that address and port, which defeats DNS rebinding (a hostile name
//     resolving to 127.0.0.1 still sends its own Host).
//   - A random token, printed once in the URL, becomes an HttpOnly,
//     SameSite=Strict cookie; every request needs it, so another local user
//     or a page that guesses the port reads nothing.
//   - A write is a POST carrying the token in a header and the server's own
//     Origin; a cross-site form cannot set the header, and a cross-site
//     script cannot read the token or pass CORS, which is never answered.
//   - The pages load no inline script under a strict Content-Security-Policy,
//     and React puts every string into the DOM as text, so a title holding
//     markup renders as the characters it is. Markdown becomes React elements
//     too: HTML in it is text, and links and images are limited in
//     web/src/components/Markdown.tsx. The one inline style the UI
//     needs (Radix's scroll lock) is admitted by a per-page nonce, not by
//     'unsafe-inline'.
//
// Every write goes through the core's Store, under the tracker lock, and
// regenerates the views exactly as the CLI does.
package web

import (
	"cmp"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"embed"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io/fs"
	"maps"
	"net"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/hvish/taskroll"
)

// dist is the built UI (web/ in the repository, built with `pnpm build`);
// it is committed so that `go install` ships it without Node.
//
//go:embed all:dist
var dist embed.FS

// cookiePrefix names the cookie that carries the session token after the
// first visit. Browsers do not separate cookies by port, so the name carries
// the server's: two boards served at once keep a session each.
const cookiePrefix = "taskroll_session_"

func (s *Server) cookieName() string {
	_, port, _ := net.SplitHostPort(s.host)
	return cookiePrefix + port
}

// csp is the policy for every response; the page adds its style nonce.
const csp = "default-src 'none'; script-src 'self'; style-src 'self'%s; font-src 'self'; connect-src 'self'; img-src 'self' data:; base-uri 'none'; form-action 'none'; frame-ancestors 'none'"

// maxBody bounds a request body; the largest legitimate one is an edit of a
// description, which carries the old text and the new.
const maxBody = 64 << 10

// Server serves one tracker to one person.
type Server struct {
	// Open returns the project fresh for each request, so a change made by
	// the CLI or another agent shows on the next load.
	Open  func() (*taskroll.Project, error)
	Actor string
	token string
	host  string // the Host every request must name, e.g. 127.0.0.1:7788
	// changed is told of every write asked for; nil on the local server.
	changed func(s session, args []string, err error)
}

// session is who a request comes from, and the token its writes must carry.
type session struct {
	account, actor, csrf string
}

type sessionKey struct{}

func withSession(r *http.Request, s session) *http.Request {
	return r.WithContext(context.WithValue(r.Context(), sessionKey{}, s))
}

func who(r *http.Request) session {
	s, _ := r.Context().Value(sessionKey{}).(session)
	return s
}

func (s *Server) note(r *http.Request, err error, args ...string) {
	if s.changed != nil {
		s.changed(who(r), args, err)
	}
}

// New makes a server with a fresh session token.
func New(open func() (*taskroll.Project, error), actor string) (*Server, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return nil, err
	}
	return &Server{Open: open, Actor: actor, token: hex.EncodeToString(b)}, nil
}

// Listen binds the loopback interface; port 0 picks a free port.
func (s *Server) Listen(port int) (net.Listener, error) {
	ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", port))
	if err != nil {
		return nil, err
	}
	s.host = ln.Addr().String()
	return ln, nil
}

// URL is the address to open, carrying the session token.
func (s *Server) URL() string { return "http://" + s.host + "/?token=" + s.token }

// Serve runs until the listener closes.
func (s *Server) Serve(ln net.Listener) error {
	srv := &http.Server{
		Handler:           s.Handler(),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    16 << 10,
	}
	return srv.Serve(ln)
}

// Handler is the whole application, behind the guards.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	s.routes(mux)
	return s.guard(mux)
}

// routes are the UI and its API, which both servers answer.
func (s *Server) routes(mux *http.ServeMux) {
	files, _ := fs.Sub(dist, "dist")
	assets := http.FileServerFS(files)
	mux.HandleFunc("GET /assets/", func(w http.ResponseWriter, r *http.Request) {
		// Asset names carry a content hash, so a cached copy is never stale.
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		assets.ServeHTTP(w, r)
	})
	mux.HandleFunc("GET /{$}", s.page)
	for _, path := range viewPaths {
		mux.HandleFunc("GET "+path, s.page)
	}
	mux.HandleFunc("GET /items/{id}", s.page)
	mux.HandleFunc("GET /api/meta", s.meta)
	mux.HandleFunc("GET /api/items", s.items)
	mux.HandleFunc("GET /api/items/{id}", s.item)
	mux.HandleFunc("GET /api/epics", s.epics)
	mux.HandleFunc("POST /api/items/{id}/status", s.setStatus)
	mux.HandleFunc("POST /api/items/{id}/edit", s.edit)
	mux.HandleFunc("POST /api/items/{id}/comments", s.comment)
	mux.HandleFunc("POST /api/tasks", s.addTask)
}

// secure sets the headers every response carries.
func secure(h http.Header) {
	h.Set("Content-Security-Policy", fmt.Sprintf(csp, ""))
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("X-Frame-Options", "DENY")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("Cache-Control", "no-store")
	h.Set("Cross-Origin-Opener-Policy", "same-origin")
	h.Set("Cross-Origin-Resource-Policy", "same-origin")
}

// guard applies the checks every request passes before any handler runs.
func (s *Server) guard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		secure(w.Header())
		if r.Host != s.host {
			http.Error(w, "wrong host", http.StatusMisdirectedRequest)
			return
		}
		// The landing URL carries the token once; it becomes a cookie and
		// the browser is sent to a clean URL, so the token leaves the
		// address bar and the history.
		if t := r.URL.Query().Get("token"); t != "" && r.Method == http.MethodGet && isPage(r.URL.Path) {
			if !s.valid(t) {
				http.Error(w, "forbidden", http.StatusForbidden)
				return
			}
			http.SetCookie(w, &http.Cookie{Name: s.cookieName(), Value: s.token, Path: "/", HttpOnly: true, SameSite: http.SameSiteStrictMode})
			http.Redirect(w, r, r.URL.Path, http.StatusSeeOther)
			return
		}
		c, err := r.Cookie(s.cookieName())
		if err != nil || !s.valid(c.Value) {
			if r.Method == http.MethodGet && isPage(r.URL.Path) {
				noSession(w)
				return
			}
			http.Error(w, "forbidden: open the URL the serve command printed", http.StatusForbidden)
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			if !s.valid(r.Header.Get("X-Taskroll-Token")) || r.Header.Get("Origin") != "http://"+s.host {
				http.Error(w, "forbidden", http.StatusForbidden)
				return
			}
			if ct := r.Header.Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
				http.Error(w, "json only", http.StatusUnsupportedMediaType)
				return
			}
			r.Body = http.MaxBytesReader(w, r.Body, maxBody)
		}
		next.ServeHTTP(w, withSession(r, session{actor: s.Actor, csrf: s.token}))
	})
}

// noSessionPage answers a person who follows a link to the board, or to an
// item, without the session the printed URL starts: a stale tab, a link from
// a doc, a server restarted since. It names no item and carries no data.
const noSessionText = `<p>The local board only opens through the link <code>taskroll serve</code> prints, which carries a one-time token. Each run prints a new one.</p>
<p>Run <code>taskroll serve</code> in the repository and open the link it prints. To link to an item from a document, set <code>browse_url</code> in the tracker's settings and use the link <code>taskroll show</code> prints.</p>`

const noticePage = `<!doctype html>
<html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1">
<title>taskroll: %s</title>
<style nonce="%s">
:root{color-scheme:light dark;--fg:#171717;--muted:#525252;--bg:#fafafa;--card:#fff;--line:#e5e5e5}
@media (prefers-color-scheme:dark){:root{--fg:#f5f5f5;--muted:#a3a3a3;--bg:#0a0a0a;--card:#171717;--line:#262626}}
body{margin:0;min-height:100vh;display:grid;place-items:center;background:var(--bg);color:var(--fg);font:15px/1.6 system-ui,sans-serif;padding:16px}
main{max-width:34rem;background:var(--card);border:1px solid var(--line);border-radius:12px;padding:28px 32px}
h1{font-size:18px;margin:0 0 8px}p{margin:8px 0;color:var(--muted)}
code{font:13px ui-monospace,monospace;background:var(--bg);border:1px solid var(--line);border-radius:6px;padding:2px 6px;color:var(--fg)}
</style></head><body><main>
<h1>%s</h1>
%s
</main></body></html>
`

func noSession(w http.ResponseWriter) {
	notice(w, http.StatusForbidden, "This taskroll session has ended, or has not started", noSessionText)
}

// notice answers with a page of its own, outside the application. body is
// HTML, so whatever it quotes must be escaped by the caller.
func notice(w http.ResponseWriter, status int, title, body string) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		http.Error(w, title, status)
		return
	}
	nonce := base64.StdEncoding.EncodeToString(b)
	w.Header().Set("Content-Security-Policy", fmt.Sprintf(csp, " 'nonce-"+nonce+"'"))
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	_, _ = fmt.Fprintf(w, noticePage, html.EscapeString(title), nonce, html.EscapeString(title), body)
}

// viewPaths are the UI's own addresses beside the board at / and the items.
var viewPaths = []string{"/list", "/epics"}

// isPage reports whether a path is one the application shell answers, so a
// printed or linked URL with the token lands where it points.
func isPage(path string) bool {
	return path == "/" || slices.Contains(viewPaths, path) || (strings.HasPrefix(path, "/items/") && !strings.Contains(path[len("/items/"):], "/"))
}

func (s *Server) valid(t string) bool {
	return subtle.ConstantTimeCompare([]byte(t), []byte(s.token)) == 1
}

// Title is what the browser tab shows for a project: "<name> - taskroll",
// or taskroll alone when the tracker names none. The UI composes the same.
func Title(name string) string {
	if name == "" {
		return "taskroll"
	}
	return name + " - taskroll"
}

// page is the application shell, for the views and for an item's own URL.
// The token and a fresh style nonce reach the script through meta tags it
// reads, never through inline script. The title is the project's from the
// first paint; a tracker that does not read leaves it plain, and the UI
// reports why.
func (s *Server) page(w http.ResponseWriter, r *http.Request) {
	raw, err := dist.ReadFile("dist/index.html")
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	nonce := base64.StdEncoding.EncodeToString(b)
	title := Title("")
	if p, err := s.Open(); err == nil {
		title = Title(p.Settings.Name)
	}
	page := strings.NewReplacer("{{TOKEN}}", who(r).csrf, "{{NONCE}}", nonce, "{{TITLE}}", html.EscapeString(title)).Replace(string(raw))
	w.Header().Set("Content-Security-Policy", fmt.Sprintf(csp, " 'nonce-"+nonce+"'"))
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write([]byte(page))
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(true)
	_ = enc.Encode(v)
}

func fail(w http.ResponseWriter, status int, err error) {
	writeJSON(w, status, map[string]string{"error": err.Error()})
}

func decode(r *http.Request, v any) error {
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	return dec.Decode(v)
}

// Meta is what the forms and filters need to know about the tracker.
type Meta struct {
	Name     string                 `json:"name,omitempty"` // the project's, from the settings
	Actor    string                 `json:"actor"`
	Hosted   bool                   `json:"hosted,omitempty"` // a shared server: it has sign-out and access tokens
	Statuses []string               `json:"statuses"`
	Sizes    []string               `json:"sizes"`
	Types    []string               `json:"types"`
	Labels   []string               `json:"labels"`
	Epics    []taskroll.EpicSummary `json:"epics"`
	Fields   []taskroll.FieldSpec   `json:"fields"`
	Markers  []taskroll.MarkerSpec  `json:"markers"`
	Series   map[string][]string    `json:"series"` // epic id -> id prefixes its tasks use, most used first
}

func (s *Server) meta(w http.ResponseWriter, r *http.Request) {
	p, x, err := s.index()
	if err != nil {
		fail(w, http.StatusInternalServerError, err)
		return
	}
	m := Meta{Name: p.Settings.Name, Actor: who(r).actor, Hosted: s.changed != nil, Statuses: taskroll.Statuses, Fields: p.Settings.Epic.Fields, Markers: p.Settings.Epic.Markers, Series: map[string][]string{}}
	for _, z := range p.Settings.Sizes {
		m.Sizes = append(m.Sizes, z.Name)
	}
	labels := map[string]bool{}
	types := map[string]bool{}
	for _, f := range x.Files {
		uses := map[string]int{}
		for _, it := range f.Items {
			types[it.Type] = true
			for _, l := range it.Labels {
				labels[l] = true
			}
			if f.IsEpic() {
				if pre := taskroll.Prefix(it.ID); pre != "" {
					uses[pre]++
				}
			}
		}
		// A task keeps its id when it moves, so an epic can hold a few of
		// another's series; the one it uses most is its own.
		if len(uses) > 0 {
			m.Series[f.Epic.ID] = slices.SortedFunc(maps.Keys(uses), func(a, b string) int {
				return cmp.Or(cmp.Compare(uses[b], uses[a]), cmp.Compare(a, b))
			})
		}
	}
	for l := range labels {
		m.Labels = append(m.Labels, l)
	}
	for t := range types {
		m.Types = append(m.Types, t)
	}
	slices.Sort(m.Labels)
	slices.Sort(m.Types)
	for _, e := range x.Epics() {
		if e.Archived == "" {
			m.Epics = append(m.Epics, e)
		}
	}
	writeJSON(w, http.StatusOK, m)
}

// Epic is a live epic as the epics view shows it.
type Epic struct {
	taskroll.EpicSummary
	Active int    `json:"active"` // in progress or in review
	Intro  string `json:"intro,omitempty"`
}

func (s *Server) epics(w http.ResponseWriter, _ *http.Request) {
	_, x, err := s.index()
	if err != nil {
		fail(w, http.StatusInternalServerError, err)
		return
	}
	intro, active := map[string]string{}, map[string]int{}
	for _, f := range x.Files {
		intro[f.Epic.ID] = f.Epic.Intro
		for _, it := range f.Items {
			if it.Status == taskroll.StatusInProgress || it.Status == taskroll.StatusInReview {
				active[f.Epic.ID]++
			}
		}
	}
	out := []Epic{}
	for _, e := range x.Epics() {
		if e.Archived == "" {
			out = append(out, Epic{e, active[e.ID], intro[e.ID]})
		}
	}
	writeJSON(w, http.StatusOK, out)
}

// Row is an item with the joins a reader of one record cannot compute.
type Row struct {
	taskroll.Item
	Epic       string   `json:"epic"`
	Ready      bool     `json:"ready"`
	BlockedBy  []string `json:"blocked_by,omitempty"`
	Conditions []string `json:"conditions,omitempty"`
	Dependents []string `json:"dependents,omitempty"`
	// Refs maps an entry of depends or closes to the item it names. One that
	// is not here is a condition in words. What an id looks like is the
	// core's to know, not the UI's.
	Refs map[string]string `json:"refs,omitempty"`
	URL  string            `json:"url,omitempty"` // where the item reads in a repository browser
}

func rowFor(p *taskroll.Project, x *taskroll.Index, it taskroll.Item) Row {
	ids, prose := x.Blockers(it)
	r := Row{Item: it, Epic: x.EpicOf(it.ID), Ready: x.Ready(it), Dependents: x.Dependents(it.ID), URL: p.URL(x, it)}
	if it.Open() {
		r.BlockedBy, r.Conditions = ids, prose
	}
	for _, ref := range slices.Concat(it.Depends, it.Closes) {
		if id, ok := x.Ref(ref); ok {
			if r.Refs == nil {
				r.Refs = map[string]string{}
			}
			r.Refs[ref] = id
		}
	}
	return r
}

func (s *Server) index() (*taskroll.Project, *taskroll.Index, error) {
	p, err := s.Open()
	if err != nil {
		return nil, nil, err
	}
	x, err := p.Index()
	return p, x, err
}

// items lists with the CLI's filters: type, status, epic, label, size and
// text repeat or take commas; ready, blocked and all are flags.
func (s *Server) items(w http.ResponseWriter, r *http.Request) {
	p, x, err := s.index()
	if err != nil {
		fail(w, http.StatusInternalServerError, err)
		return
	}
	q := r.URL.Query()
	list := func(k string) []string {
		var out []string
		for _, v := range q[k] {
			for part := range strings.SplitSeq(v, ",") {
				if part = strings.TrimSpace(part); part != "" {
					out = append(out, part)
				}
			}
		}
		return out
	}
	f := taskroll.Filter{
		Types: list("type"), Statuses: list("status"), Epics: list("epic"), Labels: list("label"), Sizes: list("size"),
		Text: q.Get("text"), Ready: q.Get("ready") == "1", Blocked: q.Get("blocked") == "1", All: q.Get("all") == "1",
	}
	for _, st := range f.Statuses {
		if !slices.Contains(taskroll.Statuses, st) {
			fail(w, http.StatusBadRequest, fmt.Errorf("status %q is not one of %s", st, strings.Join(taskroll.Statuses, ", ")))
			return
		}
	}
	rows := []Row{}
	for _, it := range x.List(f) {
		rows = append(rows, rowFor(p, x, it))
	}
	writeJSON(w, http.StatusOK, rows)
}

func (s *Server) item(w http.ResponseWriter, r *http.Request) {
	p, x, err := s.index()
	if err != nil {
		fail(w, http.StatusInternalServerError, err)
		return
	}
	it, ok := x.Get(r.PathValue("id"))
	if !ok {
		fail(w, http.StatusNotFound, fmt.Errorf("no item %s", r.PathValue("id")))
		return
	}
	writeJSON(w, http.StatusOK, rowFor(p, x, it))
}

// writeResult answers a write: the record as it now reads, or why not.
// Validation failures are the client's to fix; anything else is ours. An
// edit begun from a value that has changed since gets the item as it is now.
func (s *Server) writeResult(w http.ResponseWriter, it taskroll.Item, err error) {
	if stale := (*staleError)(nil); errors.As(err, &stale) {
		body := map[string]any{"error": err.Error()}
		if p, x, err := s.index(); err == nil {
			if now, ok := x.Get(stale.id); ok {
				body["item"] = rowFor(p, x, now)
			}
		}
		writeJSON(w, http.StatusConflict, body)
		return
	}
	if err != nil {
		status := http.StatusUnprocessableEntity
		if errors.Is(err, taskroll.ErrNotInitialised) {
			status = http.StatusConflict
		}
		fail(w, status, err)
		return
	}
	p, x, err := s.index()
	if err != nil {
		fail(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, rowFor(p, x, it))
}

func (s *Server) setStatus(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Status string  `json:"status"`
		On     string  `json:"on,omitempty"`
		From   *string `json:"from,omitempty"` // the status the page showed
	}
	if err := decode(r, &req); err != nil {
		fail(w, http.StatusBadRequest, err)
		return
	}
	p, err := s.Open()
	if err != nil {
		fail(w, http.StatusInternalServerError, err)
		return
	}
	store := p.Store(who(r).actor)
	store.If = func(it taskroll.Item, _ string) error {
		if req.From != nil && *req.From != it.Status {
			return &staleError{it.ID, "status"}
		}
		return nil
	}
	it, err := store.SetStatus(r.PathValue("id"), req.Status, req.On)
	s.note(r, err, "status", r.PathValue("id"), req.Status, "--on="+req.On)
	s.writeResult(w, it, err)
}

func (s *Server) comment(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Body string `json:"body"`
	}
	if err := decode(r, &req); err != nil {
		fail(w, http.StatusBadRequest, err)
		return
	}
	p, err := s.Open()
	if err != nil {
		fail(w, http.StatusInternalServerError, err)
		return
	}
	it, err := p.Store(who(r).actor).Comment(r.PathValue("id"), req.Body)
	s.note(r, err, "comment", r.PathValue("id"), "--body="+req.Body)
	s.writeResult(w, it, err)
}

func (s *Server) addTask(w http.ResponseWriter, r *http.Request) {
	var req taskroll.NewTask
	if err := decode(r, &req); err != nil {
		fail(w, http.StatusBadRequest, err)
		return
	}
	p, err := s.Open()
	if err != nil {
		fail(w, http.StatusInternalServerError, err)
		return
	}
	it, err := p.AddTask(who(r).actor, req)
	s.note(r, err, "add", it.ID, "--epic="+req.Epic, "--title="+req.Title)
	s.writeResult(w, it, err)
}
