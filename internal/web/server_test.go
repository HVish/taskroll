package web

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hvish/taskroll"
)

const host = "127.0.0.1:7788"

func fixture(t *testing.T) (*Server, string) {
	t.Helper()
	dir := t.TempDir()
	f := &taskroll.File{
		Path: filepath.Join(taskroll.DataDir(dir), "epic-1-demo.jsonl"),
		Epic: taskroll.Item{ID: "epic-1-demo", Type: taskroll.TypeEpic, Schema: taskroll.SchemaVersion, Title: "Demo"},
		Items: []taskroll.Item{
			{ID: "D-001", Type: taskroll.TypeTask, Status: taskroll.StatusTodo, Title: `<img src=x onerror=alert(1)> escape me`, Size: "S"},
			{ID: "D-002", Type: taskroll.TypeTask, Status: taskroll.StatusTodo, Title: "second", Depends: []string{"D-001"}},
		},
	}
	if err := f.Save(); err != nil {
		t.Fatal(err)
	}
	s, err := New(func() (*taskroll.Project, error) { return taskroll.OpenProject(dir) }, "tester")
	if err != nil {
		t.Fatal(err)
	}
	s.host = host
	return s, dir
}

type req struct {
	method, path, body string
	host, origin       string
	cookie, header     bool
	contentType        string
}

func (s *Server) do(t *testing.T, r req) *httptest.ResponseRecorder {
	t.Helper()
	hr := httptest.NewRequest(r.method, r.path, strings.NewReader(r.body))
	hr.Host = host
	if r.host != "" {
		hr.Host = r.host
	}
	if r.cookie {
		hr.AddCookie(&http.Cookie{Name: s.cookieName(), Value: s.token})
	}
	if r.header {
		hr.Header.Set("X-Taskroll-Token", s.token)
	}
	if r.origin != "" {
		hr.Header.Set("Origin", r.origin)
	}
	if r.contentType != "" {
		hr.Header.Set("Content-Type", r.contentType)
	}
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, hr)
	return w
}

func write(path, body string) req {
	return req{method: "POST", path: path, body: body, cookie: true, header: true, origin: "http://" + host, contentType: "application/json"}
}

func TestGuards(t *testing.T) {
	s, _ := fixture(t)
	for name, c := range map[string]struct {
		r    req
		want int
	}{
		"no session":                        {req{method: "GET", path: "/api/items"}, http.StatusForbidden},
		"wrong session":                     {req{method: "GET", path: "/?token=nope"}, http.StatusForbidden},
		"a rebinding name":                  {req{method: "GET", path: "/api/items", cookie: true, host: "evil.example:7788"}, http.StatusMisdirectedRequest},
		"write without the header":          {req{method: "POST", path: "/api/items/D-001/status", body: `{"status":"done"}`, cookie: true, origin: "http://" + host, contentType: "application/json"}, http.StatusForbidden},
		"write from another origin":         {req{method: "POST", path: "/api/items/D-001/status", body: `{"status":"done"}`, cookie: true, header: true, origin: "http://evil.example", contentType: "application/json"}, http.StatusForbidden},
		"write as a form, not json":         {req{method: "POST", path: "/api/items/D-001/status", body: `status=done`, cookie: true, header: true, origin: "http://" + host, contentType: "application/x-www-form-urlencoded"}, http.StatusUnsupportedMediaType},
		"a read with the session":           {req{method: "GET", path: "/api/items", cookie: true}, http.StatusOK},
		"the page with the session":         {req{method: "GET", path: "/", cookie: true}, http.StatusOK},
		"an unknown field in a write":       {write("/api/items/D-001/status", `{"status":"done","sudo":true}`), http.StatusBadRequest},
		"a status the workflow has not got": {write("/api/items/D-001/status", `{"status":"blocked"}`), http.StatusUnprocessableEntity},
	} {
		if got := s.do(t, c.r).Code; got != c.want {
			t.Errorf("%s: %d, want %d", name, got, c.want)
		}
	}

	// A person following a link without a session gets a page that says what
	// to do, still a refusal, with nothing of the tracker in it.
	for _, path := range []string{"/", "/items/D-001"} {
		w := s.do(t, req{method: "GET", path: path})
		if w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), "taskroll serve") || strings.Contains(w.Body.String(), "D-001") {
			t.Fatalf("no session at %s: %d\n%s", path, w.Code, w.Body.String())
		}
		if csp := w.Header().Get("Content-Security-Policy"); strings.Contains(csp, "unsafe-inline") || !strings.Contains(csp, "'nonce-") {
			t.Fatalf("no-session csp: %s", csp)
		}
	}

	// The landing URL sets a strict, script-proof cookie and leaves the
	// token out of the address bar.
	w := s.do(t, req{method: "GET", path: "/?token=" + s.token})
	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/" {
		t.Fatalf("landing: %d %s", w.Code, w.Header().Get("Location"))
	}
	if dl := s.do(t, req{method: "GET", path: "/items/D-001?token=" + s.token}); dl.Code != http.StatusSeeOther || dl.Header().Get("Location") != "/items/D-001" {
		t.Fatalf("deep landing: %d %s", dl.Code, dl.Header().Get("Location"))
	}
	// Another board on another port has its own cookie, so neither
	// overwrites the other's session.
	other := &Server{token: s.token, host: "127.0.0.1:7789"}
	if s.cookieName() == other.cookieName() {
		t.Fatalf("two ports share the cookie %s", s.cookieName())
	}
	ck := w.Result().Cookies()
	if len(ck) != 1 || !ck[0].HttpOnly || ck[0].SameSite != http.SameSiteStrictMode {
		t.Fatalf("cookie: %+v", ck)
	}
	pw := s.do(t, req{method: "GET", path: "/", cookie: true})
	page := pw.Body.String()
	if !strings.Contains(page, s.token) || !strings.Contains(page, "/assets/") || strings.Contains(page, "{{") {
		t.Fatalf("page does not carry the token and the built assets:\n%s", page)
	}
	pcsp := pw.Header().Get("Content-Security-Policy")
	nonce := strings.SplitN(strings.SplitN(page, `name="taskroll-nonce" content="`, 2)[1], `"`, 2)[0]
	if !strings.Contains(pcsp, "script-src 'self';") || strings.Contains(pcsp, "unsafe-inline") || !strings.Contains(pcsp, "'nonce-"+nonce+"'") {
		t.Fatalf("page csp %q does not admit only its own nonce %q", pcsp, nonce)
	}
	if again := s.do(t, req{method: "GET", path: "/", cookie: true}).Body.String(); strings.Contains(again, nonce) {
		t.Fatal("the nonce is reused across pages")
	}
	// An item's own URL is the same application, so a deep link opens it.
	if w := s.do(t, req{method: "GET", path: "/items/D-001", cookie: true}); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "/assets/") {
		t.Fatalf("deep link: %d", w.Code)
	}
	if csp := w.Header().Get("Content-Security-Policy"); !strings.Contains(csp, "script-src 'self'") || strings.Contains(csp, "unsafe-inline") || strings.Contains(csp, "nonce") {
		t.Fatalf("csp: %s", csp)
	}
}

func TestReadsAndWrites(t *testing.T) {
	s, dir := fixture(t)

	w := s.do(t, req{method: "GET", path: "/api/items?ready=1", cookie: true})
	var rows []Row
	if err := json.Unmarshal(w.Body.Bytes(), &rows); err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || rows[0].ID != "D-001" {
		t.Fatalf("ready: %+v", rows)
	}
	// Markup in a title leaves the server escaped in the JSON; the client
	// only ever sets it as text.
	if strings.Contains(w.Body.String(), "<img") {
		t.Fatalf("markup not escaped: %s", w.Body.String())
	}

	if w := s.do(t, write("/api/items/D-001/status", `{"status":"done","on":"2026-09-30"}`)); w.Code != http.StatusOK {
		t.Fatalf("status: %d %s", w.Code, w.Body.String())
	}
	if w := s.do(t, write("/api/items/D-002/comments", `{"body":"unblocked now"}`)); w.Code != http.StatusOK {
		t.Fatalf("comment: %d %s", w.Code, w.Body.String())
	}
	w = s.do(t, write("/api/tasks", `{"epic":"epic-1-demo","series":"D","title":"third","size":"M"}`))
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"id":"D-003"`) {
		t.Fatalf("add: %d %s", w.Code, w.Body.String())
	}

	// The writes went through the store: the record changed, the stamps
	// name the server's user, and the epic file was regenerated.
	files, err := taskroll.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	f, i, _ := taskroll.Find(files, "D-001")
	if it := f.Items[i]; it.Status != taskroll.StatusDone || it.Done != "2026-09-30" || it.ClosedBy != "tester" {
		t.Fatalf("D-001: %+v", it)
	}
	_, i, _ = taskroll.Find(files, "D-002")
	if c := f.Items[i].Comments; len(c) != 1 || c[0].Author != "tester" {
		t.Fatalf("D-002 comments: %+v", c)
	}
	md, err := os.ReadFile(filepath.Join(dir, "epics", "epic-1-demo.md"))
	if err != nil || !strings.Contains(string(md), "- [x] <a id=\"d-001\"></a>**D-001**") || !strings.Contains(string(md), "**D-003** - third") {
		t.Fatalf("epic file not regenerated: %v\n%s", err, md)
	}

	w = s.do(t, req{method: "GET", path: "/api/meta", cookie: true})
	var m Meta
	if err := json.Unmarshal(w.Body.Bytes(), &m); err != nil || m.Actor != "tester" || len(m.Epics) != 1 || m.Series["epic-1-demo"][0] != "D" {
		t.Fatalf("meta: %v %+v", err, m)
	}
}

// The tab names the project, escaped, and stays plain without one.
func TestPageTitle(t *testing.T) {
	s, dir := fixture(t)
	title := func() string {
		page := s.do(t, req{method: "GET", path: "/items/D-001", cookie: true}).Body.String()
		return strings.SplitN(strings.SplitN(page, "<title>", 2)[1], "</title>", 2)[0]
	}
	if got := title(); got != "taskroll" {
		t.Errorf("no name: %q", got)
	}
	settings := `{"format": "1.2", "name": "Acme <script>alert(1)</script> & Co"}`
	if err := os.WriteFile(filepath.Join(dir, taskroll.SettingsFile), []byte(settings), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := title(); got != "Acme &lt;script&gt;alert(1)&lt;/script&gt; &amp; Co - taskroll" {
		t.Errorf("named: %q", got)
	}
	var m Meta
	if err := json.Unmarshal(s.do(t, req{method: "GET", path: "/api/meta", cookie: true}).Body.Bytes(), &m); err != nil || m.Name != "Acme <script>alert(1)</script> & Co" {
		t.Errorf("meta name: %q %v", m.Name, err)
	}
	// A tracker that does not read still serves the shell, which reports why.
	if err := os.WriteFile(filepath.Join(dir, taskroll.SettingsFile), []byte(`{"name": `), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := title(); got != "taskroll" {
		t.Errorf("broken settings: %q", got)
	}
}

func TestBodyIsBounded(t *testing.T) {
	s, _ := fixture(t)
	big := `{"body":"` + strings.Repeat("x", maxBody) + `"}`
	if w := s.do(t, write("/api/items/D-001/comments", big)); w.Code != http.StatusBadRequest {
		t.Fatalf("an oversized body: %d", w.Code)
	}
}

func TestListenIsLoopbackOnly(t *testing.T) {
	s, _ := fixture(t)
	ln, err := s.Listen(0)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()
	if !strings.HasPrefix(ln.Addr().String(), "127.0.0.1:") || !strings.HasPrefix(s.URL(), "http://127.0.0.1:") || !strings.Contains(s.URL(), "token=") {
		t.Fatalf("listening on %s, url %s", ln.Addr(), s.URL())
	}
}
