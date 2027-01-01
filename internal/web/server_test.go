package web

import (
	"encoding/json"
	"fmt"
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
		"edit without the header":           {req{method: "POST", path: "/api/items/D-001/edit", body: `{"size":{"from":"S","to":"M"}}`, cookie: true, origin: "http://" + host, contentType: "application/json"}, http.StatusForbidden},
		"edit from another origin":          {req{method: "POST", path: "/api/items/D-001/edit", body: `{"size":{"from":"S","to":"M"}}`, cookie: true, header: true, origin: "http://evil.example", contentType: "application/json"}, http.StatusForbidden},
		"edit without a session":            {req{method: "POST", path: "/api/items/D-001/edit", body: `{"size":{"from":"S","to":"M"}}`, header: true, origin: "http://" + host, contentType: "application/json"}, http.StatusForbidden},
		"edit as a form":                    {req{method: "POST", path: "/api/items/D-001/edit", body: `size=M`, cookie: true, header: true, origin: "http://" + host, contentType: "text/plain"}, http.StatusUnsupportedMediaType},
		"edit read with GET":                {req{method: "GET", path: "/api/items/D-001/edit", cookie: true}, http.StatusMethodNotAllowed},
		"edit of nothing":                   {write("/api/items/D-001/edit", `{}`), http.StatusBadRequest},
		"edit of a field there is not":      {write("/api/items/D-001/edit", `{"created_by":{"from":"","to":"x"}}`), http.StatusBadRequest},
		"edit of an item there is not":      {write("/api/items/D-999/edit", `{"size":{"from":"","to":"M"}}`), http.StatusUnprocessableEntity},
		"an epic, in a repository":          {write("/api/epics", `{"project":"","title":"x"}`), http.StatusUnprocessableEntity},
		"edit too large":                    {write("/api/items/D-001/edit", `{"title":{"from":"","to":"`+strings.Repeat("x", maxBody)+`"}}`), http.StatusBadRequest},
		"epics without a session":           {req{method: "GET", path: "/api/epics"}, http.StatusForbidden},
		"the list with the session":         {req{method: "GET", path: "/list?epic=epic-1-demo", cookie: true}, http.StatusOK},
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
	for _, path := range []string{"/", "/list", "/epics", "/items/D-001"} {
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
	if it := f.Items[i]; it.Status != taskroll.StatusDone || it.Done != "2026-09-30" || it.ClosedBy.Name != "tester" {
		t.Fatalf("D-001: %+v", it)
	}
	_, i, _ = taskroll.Find(files, "D-002")
	if c := f.Items[i].Comments; len(c) != 1 || c[0].Author.Name != "tester" {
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

func answer(t *testing.T, w *httptest.ResponseRecorder) (row Row, stale *Row) {
	t.Helper()
	if w.Code == http.StatusConflict {
		var c struct {
			Error string
			Item  *Row
		}
		if err := json.Unmarshal(w.Body.Bytes(), &c); err != nil || c.Error == "" || c.Item == nil {
			t.Fatalf("conflict: %v %s", err, w.Body.String())
		}
		return Row{}, c.Item
	}
	if err := json.Unmarshal(w.Body.Bytes(), &row); err != nil || w.Code != http.StatusOK {
		t.Fatalf("%d %v %s", w.Code, err, w.Body.String())
	}
	return row, nil
}

func TestEdit(t *testing.T) {
	s, dir := fixture(t)
	second := &taskroll.File{
		Path:  filepath.Join(taskroll.DataDir(dir), "epic-2-next.jsonl"),
		Epic:  taskroll.Item{ID: "epic-2-next", Type: taskroll.TypeEpic, Schema: taskroll.SchemaVersion, Title: "Next", Intro: "\nWhat comes *next*.\n\n"},
		Items: []taskroll.Item{{ID: "N-001", Type: taskroll.TypeTask, Status: taskroll.StatusDone, Title: "n"}, {ID: "N-002", Type: taskroll.TypeTask, Status: taskroll.StatusTodo, Title: "m"}},
	}
	if err := second.Save(); err != nil {
		t.Fatal(err)
	}
	edit := func(id, body string) (Row, *Row) {
		t.Helper()
		return answer(t, s.do(t, write("/api/items/"+id+"/edit", body)))
	}
	r, _ := edit("D-002", `{"title":{"from":"second","to":"Second task"},"description":{"from":"","to":"Why."},"size":{"from":"","to":"M"},
		"labels":{"from":[],"to":["pilot","ui"]},"depends":{"from":["D-001"],"to":["n-001","a sign-off"]}}`)
	if r.Title != "Second task" || r.Description != "Why." || r.Size != "M" || strings.Join(r.Labels, ",") != "pilot,ui" || strings.Join(r.Depends, ",") != "N-001,a sign-off" {
		t.Fatalf("edited: %+v", r)
	}
	if len(r.Refs) != 1 || r.Refs["N-001"] != "N-001" || strings.Join(r.Conditions, ",") != "a sign-off" {
		t.Fatalf("refs: %v, conditions: %v", r.Refs, r.Conditions)
	}

	// An edit begun from a value that has changed since is refused, nothing
	// of it is saved, and the answer carries the item as it is now.
	for _, body := range []string{
		`{"title":{"from":"second","to":"Mine"}}`, `{"description":{"from":"","to":"Mine"}}`, `{"size":{"from":"","to":"S"}}`,
		`{"labels":{"from":["pilot"],"to":[]}}`, `{"depends":{"from":["D-001"],"to":[]}}`, `{"epic":{"from":"epic-2-next","to":"epic-2-next"}}`,
		`{"title":{"to":"Mine"}}`, `{"size":{"from":"M","to":"S"},"title":{"from":"second","to":"Mine"}}`,
	} {
		if _, stale := edit("D-002", body); stale == nil || stale.Title != "Second task" || stale.Size != "M" {
			t.Errorf("%s was not refused as stale: %+v", body, stale)
		}
	}
	if _, stale := answer(t, s.do(t, write("/api/items/D-002/status", `{"status":"done","from":"in_review"}`))); stale == nil || stale.Status != taskroll.StatusTodo {
		t.Errorf("a status change from another status: %+v", stale)
	}
	if w := s.do(t, write("/api/items/D-002/edit", `{"size":{"from":"M","to":"HUGE"}}`)); w.Code != http.StatusUnprocessableEntity {
		t.Errorf("a size there is not: %d", w.Code)
	}

	moved, _ := edit("D-002", `{"epic":{"from":"epic-1-demo","to":"epic-2-next"}}`)
	if moved.ID != "D-002" || moved.Epic != "epic-2-next" {
		t.Fatalf("moved: %+v", moved)
	}
	if w := s.do(t, write("/api/items/D-002/edit", `{"epic":{"from":"epic-2-next","to":""}}`)); w.Code != http.StatusUnprocessableEntity {
		t.Errorf("a task without an epic: %d", w.Code)
	}
	// The epic's own series comes first, whatever moved in.
	var m Meta
	if err := json.Unmarshal(s.do(t, req{method: "GET", path: "/api/meta", cookie: true}).Body.Bytes(), &m); err != nil || strings.Join(m.Series["epic-2-next"], ",") != "N,D" {
		t.Errorf("series: %v %v", m.Series, err)
	}
	var epics []Epic
	if err := json.Unmarshal(s.do(t, req{method: "GET", path: "/api/epics", cookie: true}).Body.Bytes(), &epics); err != nil || len(epics) != 2 || epics[1].Intro != second.Epic.Intro || epics[1].Done != 1 || epics[1].Open != 2 || epics[1].Active != 0 {
		t.Errorf("epics: %+v %v", epics, err)
	}
	before := epics[1]
	s.do(t, write("/api/items/D-002/status", `{"status":"in_review"}`))
	if err := json.Unmarshal(s.do(t, req{method: "GET", path: "/api/epics", cookie: true}).Body.Bytes(), &epics); err != nil || epics[1].Active != before.Active+1 || epics[1].Open != before.Open {
		t.Errorf("one in review: %+v %v", epics, err)
	}
}

// Of edits begun from one value at the same time, one is saved.
// An epic is read, edited and commented on like any item, and brings its
// items with it.
func TestEpicAsAnItem(t *testing.T) {
	s, _ := fixture(t)
	get := func(id string) Row {
		t.Helper()
		w := s.do(t, req{method: "GET", path: "/api/items/" + id, cookie: true})
		if w.Code != http.StatusOK {
			t.Fatalf("%s: %d %s", id, w.Code, w.Body)
		}
		row, _ := answer(t, w)
		return row
	}
	if w := s.do(t, write("/api/items/D-002/comments", `{"body":"long talk"}`)); w.Code != http.StatusOK {
		t.Fatal(w.Body)
	}
	for _, status := range []string{"in_progress", "dropped"} {
		if w := s.do(t, write("/api/items/D-001/status", `{"status":"`+status+`"}`)); w.Code != http.StatusOK {
			t.Fatal(w.Body)
		}
	}
	for _, id := range []string{"epic-1-demo", "Epic-1-DEMO"} {
		row := get(id)
		if row.ID != "epic-1-demo" || row.Type != taskroll.TypeEpic || row.Status != "" || len(row.Children) != 2 {
			t.Fatalf("%s: %+v", id, row)
		}
		first, second := row.Children[0], row.Children[1]
		if first.ID != "D-001" || first.Status != taskroll.StatusDropped || first.Epic != "epic-1-demo" || second.ID != "D-002" || !second.Ready {
			t.Errorf("children: %+v", row.Children)
		}
		if second.Comments != nil {
			t.Errorf("a child brings its comments: %+v", second.Comments)
		}
	}
	if row := get("D-002"); row.Children != nil || len(row.Comments) != 1 {
		t.Errorf("a task: %+v", row)
	}

	for body, want := range map[string]string{
		`{"title":{"from":"Demo","to":"Demonstration"}}`: "Demonstration", `{"intro":{"from":"","to":"Why.\n\n- so"}}`: "\nWhy.\n\n- so\n\n",
	} {
		w := s.do(t, write("/api/items/epic-1-demo/edit", body))
		row, _ := answer(t, w)
		if w.Code != http.StatusOK || row.Title != want && row.Intro != want || len(row.Children) != 2 {
			t.Errorf("%s: %d %s", body, w.Code, w.Body)
		}
	}
	w := s.do(t, write("/api/items/epic-1-demo/edit", `{"title":{"from":"Demo","to":"Mine"}}`))
	if _, stale := answer(t, w); w.Code != http.StatusConflict || stale == nil || stale.Title != "Demonstration" || len(stale.Children) != 2 {
		t.Errorf("over a newer title: %d %s", w.Code, w.Body)
	}
	for _, path := range []string{"status", "edit"} {
		for _, body := range map[string][]string{
			"status": {`{"status":"done"}`},
			"edit": {`{"size":{"from":"","to":"S"}}`, `{"description":{"from":"","to":"x"}}`, `{"labels":{"from":[],"to":["x"]}}`, `{"depends":{"from":[],"to":["D-002"]}}`,
				`{"title":{"from":"Demonstration","to":"x"},"component":{"from":"","to":"api"}}`, `{"epic":{"from":"epic-1-demo","to":"epic-1-demo"}}`},
		}[path] {
			if w := s.do(t, write("/api/items/epic-1-demo/"+path, body)); w.Code != http.StatusUnprocessableEntity || !strings.Contains(w.Body.String(), "is an epic") {
				t.Errorf("%s of an epic: %d %s", body, w.Code, w.Body)
			}
		}
	}
	w = s.do(t, write("/api/items/epic-1-demo/comments", `{"body":"Agreed."}`))
	if row, _ := answer(t, w); w.Code != http.StatusOK || len(row.Comments) != 1 || row.Comments[0].Author.Name != "tester" || row.Title != "Demonstration" {
		t.Errorf("a comment: %d %s", w.Code, w.Body)
	}
	if w := s.do(t, req{method: "GET", path: "/api/items/epic-2-none", cookie: true}); w.Code != http.StatusNotFound {
		t.Errorf("an epic there is not: %d", w.Code)
	}
}

func TestEditsAtOnce(t *testing.T) {
	s, _ := fixture(t)
	const n = 8
	codes := make(chan int, n)
	for i := range n {
		go func() {
			codes <- s.do(t, write("/api/items/D-002/edit", fmt.Sprintf(`{"title":{"from":"second","to":"by %d"}}`, i))).Code
		}()
	}
	saved := 0
	for range n {
		switch code := <-codes; code {
		case http.StatusOK:
			saved++
		case http.StatusConflict:
		default:
			t.Errorf("%d", code)
		}
	}
	if saved != 1 {
		t.Errorf("%d edits were saved, want 1", saved)
	}
}
