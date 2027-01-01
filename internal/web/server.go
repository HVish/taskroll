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
	"io"
	"io/fs"
	"maps"
	"net"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/hvish/taskroll"
	"github.com/hvish/taskroll/internal/db"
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

// maxBody bounds a request that carries the words of an item or an epic. The
// largest is an edit of a description, with the old text and the new, each as
// long as a command can give it. maxSmall bounds every other.
const (
	maxBody  = 2 * maxCommand
	maxSmall = 64 << 10
)

func limited(w http.ResponseWriter, r *http.Request) io.ReadCloser {
	limit := int64(maxSmall)
	if p := r.URL.Path; strings.HasPrefix(p, "/api/items/") || p == "/api/epics" || p == "/api/tasks" {
		limit = maxBody
	}
	return http.MaxBytesReader(w, r.Body, limit)
}

// Projects are what a request may read and change: one tracker, or what an
// account may see of a database. A handler reaches the records no other way.
type Projects interface {
	Projects() ([]*taskroll.Project, error)
	Project(key string) (*taskroll.Project, error)
	NewProject(key, name string) error
	Rename(key, name string) error
	// People are those who can be assigned a task of a project, or with no key
	// of any, and which of them is asking.
	People(key string) (all []taskroll.Person, me int, err error)
	// Index reads one project, or with no key every one.
	Index(key string) (*taskroll.Index, []*taskroll.Project, error)
	// On runs fn on the project of an item, with the id the item has now.
	On(id string, fn func(p *taskroll.Project, id string) error) error
	// Move edits an item and takes it to the project key.
	Move(actor, id, key string, e taskroll.Edit) (taskroll.Item, error)
	// Delete puts an item in the trash, if confirm agrees to how many tasks
	// go with it; Restore takes it out again. Trash lists what is there.
	Delete(actor, id string, confirm func(it taskroll.Item, tasks int) error) (db.Deleted, error)
	Restore(id string) (db.Deleted, error)
	Trash(key string) ([]db.Deleted, error)
	// Holds counts what is in a project, and DeleteProject deletes it for good
	// when typed is its key.
	Holds(key string) (db.Holds, error)
	DeleteProject(key, typed string) (db.Holds, error)
}

// tracker is a repository's one project. It has no key to ask for it by.
type tracker struct {
	open func() (*taskroll.Project, error)
}

var errOneProject = errors.New("this board shows one repository's tracker; projects are on a server")

func (t tracker) Project(string) (*taskroll.Project, error) { return t.open() }
func (t tracker) NewProject(string, string) error           { return errOneProject }
func (t tracker) Rename(string, string) error               { return errOneProject }

func (t tracker) People(string) ([]taskroll.Person, int, error) { return nil, 0, nil }

func (t tracker) Projects() ([]*taskroll.Project, error) {
	p, err := t.open()
	return []*taskroll.Project{p}, err
}

func (t tracker) Index(string) (*taskroll.Index, []*taskroll.Project, error) {
	p, err := t.open()
	if err != nil {
		return nil, nil, err
	}
	x, err := p.Index()
	return x, []*taskroll.Project{p}, err
}

func (t tracker) On(id string, fn func(*taskroll.Project, string) error) error {
	p, err := t.open()
	if err != nil {
		return err
	}
	return fn(p, id)
}

// ErrNoTrash is why nothing is deleted from a repository's tracker.
var ErrNoTrash = errors.New("a repository's tracker has no trash: Git keeps what was there; to give an item up, set its status to dropped")

func (t tracker) Delete(string, string, func(taskroll.Item, int) error) (db.Deleted, error) {
	return db.Deleted{}, ErrNoTrash
}
func (t tracker) Restore(string) (db.Deleted, error)             { return db.Deleted{}, ErrNoTrash }
func (t tracker) Trash(string) ([]db.Deleted, error)             { return nil, ErrNoTrash }
func (t tracker) Holds(string) (db.Holds, error)                 { return db.Holds{}, errOneProject }
func (t tracker) DeleteProject(string, string) (db.Holds, error) { return db.Holds{}, errOneProject }

func (t tracker) Move(string, string, string, taskroll.Edit) (taskroll.Item, error) {
	return taskroll.Item{}, errOneProject
}

// Server serves one tracker to one person.
type Server struct {
	// projects returns what the request's session may use, fresh for each
	// one, so a change made by the CLI or another agent shows on the next
	// load.
	projects func(s session) Projects
	Actor    string
	token    string
	host     string // the Host every request must name, e.g. 127.0.0.1:7788
	// changed is told of every write asked for; nil on the local server.
	changed func(s session, project string, args []string, err error)
}

// session is who a request comes from, and the token its writes must carry.
type session struct {
	user        int    // the number of a server's user
	subject     string // the login they came by, as the provider calls it
	key         string // db.User.Key
	login       string // db.User.Session
	actor, csrf string
}

type sessionKey struct{}

func withSession(r *http.Request, s session) *http.Request {
	return r.WithContext(context.WithValue(r.Context(), sessionKey{}, s))
}

func who(r *http.Request) session {
	s, _ := r.Context().Value(sessionKey{}).(session)
	return s
}

func (s *Server) note(r *http.Request, project string, err error, args ...string) {
	if s.changed != nil {
		s.changed(who(r), project, args, err)
	}
}

func (s *Server) hosted() bool { return s.changed != nil }

func (s *Server) of(r *http.Request) Projects { return s.projects(who(r)) }

// New makes a server with a fresh session token.
func New(open func() (*taskroll.Project, error), actor string) (*Server, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return nil, err
	}
	return &Server{projects: func(session) Projects { return tracker{open} }, Actor: actor, token: hex.EncodeToString(b)}, nil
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
	mux.HandleFunc("GET /projects/", func(w http.ResponseWriter, r *http.Request) {
		if !isPage(r.URL.Path) {
			http.NotFound(w, r)
			return
		}
		s.page(w, r)
	})
	mux.HandleFunc("GET /api/projects", s.listProjects)
	mux.HandleFunc("POST /api/projects", s.newProject)
	mux.HandleFunc("POST /api/projects/{key}/rename", s.renameProject)
	mux.HandleFunc("GET /api/projects/{key}/holds", s.holds)
	mux.HandleFunc("POST /api/projects/{key}/delete", s.deleteProject)
	mux.HandleFunc("GET /api/trash", s.trash)
	mux.HandleFunc("POST /api/items/{id}/delete", s.deleteItem)
	mux.HandleFunc("POST /api/items/{id}/restore", s.restoreItem)
	mux.HandleFunc("GET /api/meta", s.meta)
	mux.HandleFunc("GET /api/items", s.items)
	mux.HandleFunc("GET /api/items/{id}", s.item)
	mux.HandleFunc("GET /api/epics", s.epics)
	mux.HandleFunc("POST /api/epics", s.newEpic)
	mux.HandleFunc("POST /api/items/{id}/status", s.setStatus)
	mux.HandleFunc("POST /api/items/{id}/edit", s.edit)
	mux.HandleFunc("POST /api/items/{id}/reorder", s.reorder)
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
			r.Body = limited(w, r)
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
var viewPaths = []string{"/list", "/epics", "/trash"}

// projectPath is a view of one project, or of all of them. A key is typed in
// any case, like an id.
var projectPath = regexp.MustCompile(`^/projects/((?i:all|[A-Z][A-Z0-9]{1,9}))(?:/(?:list|epics|trash))?$`)

// isPage reports whether a path is one the application shell answers, so a
// printed or linked URL with the token lands where it points.
func isPage(path string) bool {
	return path == "/" || slices.Contains(viewPaths, path) || projectPath.MatchString(path) || (strings.HasPrefix(path, "/items/") && !strings.Contains(path[len("/items/"):], "/"))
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
	key := ""
	if m := projectPath.FindStringSubmatch(r.URL.Path); m != nil {
		key = m[1]
	}
	if key != "" || !s.hosted() {
		if p, err := s.of(r).Project(key); err == nil {
			title = Title(p.Settings.Name)
		}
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
	Name     string        `json:"name,omitempty"`     // the project's, from the settings
	Project  string        `json:"project,omitempty"`  // its key; none when the answer is for all of them
	Projects []ProjectInfo `json:"projects,omitempty"` // on a shared server
	Actor    string        `json:"actor"`
	Hosted   bool          `json:"hosted,omitempty"` // a shared server: it has sign-out and access tokens
	Statuses []string      `json:"statuses"`
	Sizes    []string      `json:"sizes"`
	Types    []string      `json:"types"`
	Labels   []string      `json:"labels"`
	// Components are the ones in use; nil where tasks have none.
	Components []string `json:"components,omitempty"`
	// People are those a task can be assigned to, and then the ones who only
	// still have some; Me is the handle of who asks. Neither in a repository.
	People  []Person              `json:"people,omitempty"`
	Me      string                `json:"me,omitempty"`
	Epics   []EpicInfo            `json:"epics"`
	Fields  []taskroll.FieldSpec  `json:"fields"`
	Markers []taskroll.MarkerSpec `json:"markers"`
	Series  map[string][]string   `json:"series"` // epic id -> id prefixes its tasks use, most used first
}

// Person is who a task is for, as the board shows them.
type Person struct {
	ID   string `json:"id,omitempty"` // the handle they are chosen by; none in a repository
	Name string `json:"name"`
	Gone bool   `json:"gone,omitempty"` // has no access, and cannot be chosen
}

func personFor(p taskroll.Person) Person { return Person{p.Handle(), p.Label(), p.Gone} }

// EpicInfo is a live epic and the key of its project.
type EpicInfo struct {
	taskroll.EpicSummary
	Project string `json:"project,omitempty"`
}

// ProjectInfo is a project as the list of them shows it.
type ProjectInfo struct {
	Key  string `json:"key"`
	Name string `json:"name"`
}

// ProjectInfos lists projects.
func ProjectInfos(in []*taskroll.Project) []ProjectInfo {
	out := []ProjectInfo{}
	for _, p := range in {
		out = append(out, ProjectInfo{p.Settings.Key, p.Settings.Name})
	}
	return out
}

func (s *Server) listProjects(w http.ResponseWriter, r *http.Request) {
	all, err := s.of(r).Projects()
	if err != nil {
		failed(w, err)
		return
	}
	writeJSON(w, http.StatusOK, ProjectInfos(all))
}

func (s *Server) newProject(w http.ResponseWriter, r *http.Request) {
	var req ProjectInfo
	if err := decode(r, &req); err != nil {
		fail(w, http.StatusBadRequest, err)
		return
	}
	req.Key = taskroll.ProjectKey(req.Key)
	err := s.of(r).NewProject(req.Key, req.Name)
	s.note(r, req.Key, err, "project", "new", req.Key, "--name="+req.Name)
	s.writeProject(w, r, req.Key, err)
}

func (s *Server) renameProject(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name string `json:"name"`
	}
	if err := decode(r, &req); err != nil {
		fail(w, http.StatusBadRequest, err)
		return
	}
	key := taskroll.ProjectKey(r.PathValue("key"))
	err := s.of(r).Rename(key, req.Name)
	s.note(r, key, err, "project", "rename", key, "--name="+req.Name)
	s.writeProject(w, r, key, err)
}

func (s *Server) writeProject(w http.ResponseWriter, r *http.Request, key string, err error) {
	if err != nil {
		unprocessable(w, err)
		return
	}
	p, err := s.of(r).Project(key)
	if err != nil {
		failed(w, err)
		return
	}
	writeJSON(w, http.StatusOK, ProjectInfos([]*taskroll.Project{p})[0])
}

// projectOf is the key of the project a request asks for, "" for all of them.
func projectOf(r *http.Request) string {
	key := taskroll.ProjectKey(r.URL.Query().Get("project"))
	if key == taskroll.AllProjects {
		return ""
	}
	return key
}

func (s *Server) meta(w http.ResponseWriter, r *http.Request) {
	key := projectOf(r)
	x, in, err := s.of(r).Index(key)
	if err != nil {
		failed(w, err)
		return
	}
	m := Meta{Actor: who(r).actor, Hosted: s.hosted(), Statuses: taskroll.Statuses, Series: map[string][]string{}, Sizes: []string{}}
	if s.hosted() {
		all, err := s.of(r).Projects()
		if err != nil {
			failed(w, err)
			return
		}
		m.Projects = ProjectInfos(all)
		people, me, err := s.of(r).People(key)
		if err != nil {
			failed(w, err)
			return
		}
		m.Me = taskroll.Person{ID: me}.Handle()
		for _, p := range append(people, x.Assigned()...) {
			if i := slices.IndexFunc(m.People, func(have Person) bool { return have.ID == p.Handle() }); i < 0 {
				m.People = append(m.People, personFor(p))
			}
		}
	}
	if key != "" || !s.hosted() {
		p := in[0].Settings
		m.Name, m.Project, m.Fields, m.Markers = p.Name, p.Key, p.Epic.Fields, p.Epic.Markers
	}
	for _, p := range in {
		for _, z := range p.Settings.Sizes {
			if !slices.Contains(m.Sizes, z.Name) {
				m.Sizes = append(m.Sizes, z.Name)
			}
		}
	}
	components := map[string]bool{}
	labels := map[string]bool{}
	types := map[string]bool{}
	for _, f := range x.Files {
		uses := map[string]int{}
		for _, it := range f.Items {
			types[it.Type] = true
			if it.Component != "" {
				components[it.Component] = true
			}
			for _, l := range it.Labels {
				labels[l] = true
			}
			if f.IsEpic() && keyOf(f.Epic.ID) == "" { // where an id is asked for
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
	m.Components = slices.Sorted(maps.Keys(components))
	slices.Sort(m.Labels)
	slices.Sort(m.Types)
	for _, e := range x.Epics() {
		if e.Archived == "" {
			m.Epics = append(m.Epics, EpicInfo{e, keyOf(e.ID)})
		}
	}
	writeJSON(w, http.StatusOK, m)
}

// keyOf is the key of the project an id belongs to, "" in a repository's
// tracker of format 1.
func keyOf(id string) string {
	key, _, _ := taskroll.Keyed(id)
	return key
}

// Epic is a live epic as the epics view shows it.
type Epic struct {
	EpicInfo
	Active int    `json:"active"` // in progress or in review
	Intro  string `json:"intro,omitempty"`
}

func (s *Server) epics(w http.ResponseWriter, r *http.Request) {
	out, err := epicsOf(s.of(r), projectOf(r))
	if err != nil {
		failed(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

var errEpicByCommand = errors.New("in a repository an epic is created with taskroll epic new")

func (s *Server) newEpic(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Project string `json:"project"`
		Title   string `json:"title"`
		Intro   string `json:"intro,omitempty"` // markdown
	}
	if err := decode(r, &req); err != nil {
		fail(w, http.StatusBadRequest, err)
		return
	}
	if !s.hosted() {
		unprocessable(w, errEpicByCommand)
		return
	}
	req.Project = taskroll.ProjectKey(req.Project)
	all := s.of(r)
	p, err := all.Project(req.Project)
	id := ""
	if err == nil {
		id, err = p.CreateEpic(who(r).actor, taskroll.NewEpic{Title: req.Title, Description: req.Intro})
	}
	s.note(r, req.Project, err, "epic", "new", id, "--title="+req.Title, "--intro="+req.Intro)
	if err != nil {
		unprocessable(w, err)
		return
	}
	epics, err := epicsOf(all, req.Project)
	i := slices.IndexFunc(epics, func(e Epic) bool { return e.ID == id })
	if err != nil || i < 0 {
		failed(w, cmp.Or(err, fmt.Errorf("%s was created and cannot be read", id)))
		return
	}
	writeJSON(w, http.StatusOK, epics[i])
}

// epicsOf is the live epics of one project, or of all with no key.
func epicsOf(all Projects, project string) ([]Epic, error) {
	x, _, err := all.Index(project)
	if err != nil {
		return nil, err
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
			out = append(out, Epic{EpicInfo{e, keyOf(e.ID)}, active[e.ID], intro[e.ID]})
		}
	}
	return out, nil
}

// Row is an item with the joins a reader of one record cannot compute.
type Row struct {
	taskroll.Item
	Assignee   *Person  `json:"assignee,omitempty"` // in place of the item's name of them
	Epic       string   `json:"epic"`
	Project    string   `json:"project,omitempty"` // the key of its project
	Former     []string `json:"former,omitempty"`  // the ids it had in other projects
	Ready      bool     `json:"ready"`
	BlockedBy  []string `json:"blocked_by,omitempty"`
	Conditions []string `json:"conditions,omitempty"`
	Dependents []string `json:"dependents,omitempty"`
	// Refs maps an entry of depends or closes to the item it names. One that
	// is not here is a condition in words. What an id looks like is the
	// core's to know, not the UI's.
	Refs map[string]string `json:"refs,omitempty"`
	URL  string            `json:"url,omitempty"` // where the item reads in a repository browser
	// Children are the items of an epic that is read on its own, in their
	// order, without their descriptions and comments.
	Children []Row `json:"children,omitempty"`
}

func rowFor(in []*taskroll.Project, x *taskroll.Index, it taskroll.Item) Row {
	key := keyOf(it.ID)
	p := in[max(0, slices.IndexFunc(in, func(p *taskroll.Project) bool { return p.Settings.Key == key }))]
	ids, prose := x.Blockers(it)
	r := Row{Item: it, Epic: x.EpicOf(it.ID), Ready: x.Ready(it), Dependents: x.Dependents(it.ID), Project: key, Former: x.Former(it.ID), URL: p.URL(x, it)}
	if it.Open() {
		r.BlockedBy, r.Conditions = ids, prose
	}
	if it.Assignee != (taskroll.Person{}) {
		p := personFor(it.Assignee)
		r.Assignee = &p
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

// readItem reads the item an id leads to, with the project it is in.
func readItem(all Projects, id string) (row Row, err error) {
	err = all.On(id, func(p *taskroll.Project, id string) error {
		x, in, err := all.Index(p.Settings.Key)
		if err != nil {
			return err
		}
		it, ok := x.Get(id)
		// Get knows epics only where they are numbered like any item.
		var items []taskroll.Item
		if i := slices.IndexFunc(x.Files, func(f *taskroll.File) bool { return f.IsEpic() && strings.EqualFold(f.Epic.ID, id) }); i >= 0 {
			it, items, ok = x.Files[i].Epic, x.Files[i].Items, true
		}
		if !ok {
			return &taskroll.NoItemError{ID: id}
		}
		if it.Archived != "" { // an epic, of which only the heading is left
			return &taskroll.ArchivedError{ID: id}
		}
		row = rowFor(in, x, it)
		for _, child := range items {
			c := rowFor(in, x, child)
			c.Description, c.Comments = "", nil
			row.Children = append(row.Children, c)
		}
		return nil
	})
	return row, err
}

// failed answers a read that did not work.
func failed(w http.ResponseWriter, err error) {
	status := http.StatusInternalServerError
	if noItem, noProject := (*taskroll.NoItemError)(nil), (*db.NoProjectError)(nil); errors.As(err, &noItem) || errors.As(err, &noProject) {
		status = http.StatusNotFound
	} else if archived, deleted := (*taskroll.ArchivedError)(nil), (*taskroll.DeletedError)(nil); errors.As(err, &archived) {
		status = http.StatusGone
	} else if errors.As(err, &deleted) {
		// restore is what to restore to have it back: the item, or its epic.
		writeJSON(w, http.StatusGone, map[string]string{"error": err.Error(), "restore": cmp.Or(deleted.With, deleted.ID)})
		return
	}
	fail(w, status, err)
}

// unprocessable answers a write that did not work, which is the client's to
// fix.
func unprocessable(w http.ResponseWriter, err error) {
	noProject, archived, deleted := (*db.NoProjectError)(nil), (*taskroll.ArchivedError)(nil), (*taskroll.DeletedError)(nil)
	if errors.As(err, &noProject) || errors.As(err, &archived) || errors.As(err, &deleted) {
		failed(w, err)
		return
	}
	fail(w, http.StatusUnprocessableEntity, err)
}

// items lists with the CLI's filters: type, status, epic, label, component,
// assignee, size and text repeat or take commas; ready, blocked and all are flags.
func (s *Server) items(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	x, in, err := s.of(r).Index(projectOf(r))
	if err != nil {
		failed(w, err)
		return
	}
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
		Types: list("type"), Statuses: list("status"), Epics: list("epic"), Labels: list("label"), Sizes: list("size"), Components: list("component"),
		Text: q.Get("text"), Ready: q.Get("ready") == "1", Blocked: q.Get("blocked") == "1", All: q.Get("all") == "1",
	}
	for _, st := range f.Statuses {
		if !slices.Contains(taskroll.Statuses, st) {
			fail(w, http.StatusBadRequest, fmt.Errorf("status %q is not one of %s", st, strings.Join(taskroll.Statuses, ", ")))
			return
		}
	}
	if asked := list("assignee"); len(asked) > 0 {
		people, me, err := s.of(r).People(projectOf(r))
		if err != nil {
			failed(w, err)
			return
		}
		if !s.hosted() {
			err = taskroll.ErrNoAccounts
		} else {
			f.Assignees, err = x.PickAssignees(asked, people, me)
		}
		if err != nil {
			fail(w, http.StatusBadRequest, err)
			return
		}
	}
	rows := []Row{}
	for _, it := range x.List(f) {
		rows = append(rows, rowFor(in, x, it))
	}
	writeJSON(w, http.StatusOK, rows)
}

func (s *Server) item(w http.ResponseWriter, r *http.Request) {
	row, err := readItem(s.of(r), r.PathValue("id"))
	if err != nil {
		failed(w, err)
		return
	}
	writeJSON(w, http.StatusOK, row)
}

// change runs a write on the item the request names and answers with it.
func (s *Server) change(w http.ResponseWriter, r *http.Request, fn func(p *taskroll.Project, id string) (taskroll.Item, error), args ...string) {
	var it taskroll.Item
	key := ""
	err := s.of(r).On(r.PathValue("id"), func(p *taskroll.Project, id string) (err error) {
		key = p.Settings.Key
		it, err = fn(p, id)
		return err
	})
	s.note(r, key, err, args...)
	s.writeResult(w, r, it, err)
}

// writeResult answers a write: the record as it now reads, or why not.
// Validation failures are the client's to fix; anything else is ours. An
// edit begun from a value that has changed since gets the item as it is now.
func (s *Server) writeResult(w http.ResponseWriter, r *http.Request, it taskroll.Item, err error) {
	if stale := (*staleError)(nil); errors.As(err, &stale) {
		body := map[string]any{"error": err.Error()}
		if row, err := readItem(s.of(r), stale.id); err == nil {
			body["item"] = row
		}
		writeJSON(w, http.StatusConflict, body)
		return
	}
	if err != nil {
		if errors.Is(err, taskroll.ErrNotInitialised) {
			fail(w, http.StatusConflict, err)
			return
		}
		unprocessable(w, err)
		return
	}
	row, err := readItem(s.of(r), it.ID)
	if err != nil {
		failed(w, err)
		return
	}
	writeJSON(w, http.StatusOK, row)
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
	id := r.PathValue("id")
	s.change(w, r, func(p *taskroll.Project, id string) (taskroll.Item, error) {
		store := p.Store(who(r).actor)
		store.If = func(it taskroll.Item, _ string) error {
			if req.From != nil && *req.From != it.Status {
				return &staleError{it.ID, "status"}
			}
			return nil
		}
		return store.SetStatus(id, req.Status, req.On)
	}, "status", id, req.Status, "--on="+req.On)
}

// reorder puts an item in another place in the order, beside neighbours it
// names by id.
func (s *Server) reorder(w http.ResponseWriter, r *http.Request) {
	var to struct {
		First  bool   `json:"first,omitempty"`
		Last   bool   `json:"last,omitempty"`
		Before string `json:"before,omitempty"`
		After  string `json:"after,omitempty"`
	}
	if err := decode(r, &to); err != nil {
		fail(w, http.StatusBadRequest, err)
		return
	}
	args := []string{"reorder", r.PathValue("id")}
	for _, a := range []struct {
		flag  string
		given bool
	}{{"--first", to.First}, {"--last", to.Last}, {"--after=" + to.After, to.After != ""}, {"--before=" + to.Before, to.Before != ""}} {
		if a.given {
			args = append(args, a.flag)
		}
	}
	s.change(w, r, func(p *taskroll.Project, id string) (taskroll.Item, error) {
		return taskroll.Item{ID: id}, p.Reorder(id, taskroll.Place(to))
	}, args...)
}

func (s *Server) comment(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Body string `json:"body"`
	}
	if err := decode(r, &req); err != nil {
		fail(w, http.StatusBadRequest, err)
		return
	}
	s.change(w, r, func(p *taskroll.Project, id string) (taskroll.Item, error) {
		return p.Store(who(r).actor).Comment(id, req.Body)
	}, "comment", r.PathValue("id"), "--body="+req.Body)
}

func (s *Server) addTask(w http.ResponseWriter, r *http.Request) {
	var req struct {
		taskroll.NewTask
		Project string `json:"project,omitempty"`
	}
	if err := decode(r, &req); err != nil {
		fail(w, http.StatusBadRequest, err)
		return
	}
	req.Project = taskroll.ProjectKey(req.Project)
	p, err := s.of(r).Project(req.Project)
	var it taskroll.Item
	if err == nil {
		it, err = p.AddTask(who(r).actor, req.NewTask)
	}
	args := []string{"add", it.ID, "--epic=" + req.Epic, "--title=" + req.Title}
	if req.Assignee != "" {
		args = append(args, assigneeArg(req.Assignee, it))
	}
	s.note(r, req.Project, err, args...)
	s.writeResult(w, r, it, err)
}
