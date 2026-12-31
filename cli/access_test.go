package cli

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hvish/taskroll"
	"github.com/hvish/taskroll/internal/db"
	"github.com/hvish/taskroll/internal/oidctest"
	"github.com/hvish/taskroll/internal/web"
)

// deniedServer is the server as it is run, but for the rule: the user 1
// may not use the project HID. It returns the board's address, a signed-in
// browser with its write token, and an access token. data is its directory.
func deniedServer(t *testing.T, data string) (at string, browser *http.Client, csrf, token string, all *db.View) {
	t.Helper()
	idp := oidctest.New(t)
	store, err := db.Create(data)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	all = store.For(0, everything)
	for _, key := range []string{"HID", "SHOP"} {
		if err := all.NewProject(key, map[string]string{"HID": "Concealed", "SHOP": "Web shop"}[key]); err != nil {
			t.Fatal(err)
		}
		p, err := all.Project(key)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := p.CreateEpic("ana", taskroll.NewEpic{Title: map[string]string{"HID": "Concealed epic", "SHOP": "Epic"}[key]}); err != nil {
			t.Fatal(err)
		}
	}
	put := func(key string, n taskroll.NewTask) {
		t.Helper()
		p, err := all.Project(key)
		if err != nil {
			t.Fatal(err)
		}
		n.Epic = key + "-1"
		if _, err := p.AddTask("ana", n); err != nil {
			t.Fatal(err)
		}
	}
	put("HID", taskroll.NewTask{Title: "Concealed task", Component: "concealed", Labels: []string{"concealed"}})
	put("SHOP", taskroll.NewTask{Title: "waits", Depends: []string{"HID-2"}, Closes: []string{"HID-2"}})
	put("SHOP", taskroll.NewTask{Title: "waited for"})
	put("HID", taskroll.NewTask{Title: "Concealed too", Depends: []string{"SHOP-3"}})
	put("SHOP", taskroll.NewTask{Title: "Concealed by a move"})
	if _, err := all.Move("ana", "SHOP-4", "HID", taskroll.Edit{Epic: "HID-1"}); err != nil {
		t.Fatal(err)
	}
	put("HID", taskroll.NewTask{Title: "Concealed in the trash"}) // HID-5
	if _, err := all.Delete("ana", "HID-5", func(taskroll.Item, int) error { return nil }); err != nil {
		t.Fatal(err)
	}

	srv := httptest.NewUnstartedServer(nil)
	at = "http://" + srv.Listener.Addr().String()
	cfg := hostedConfig(store, at, func(user int, key string) bool { return user == 1 && key != "HID" })
	cfg.Issuer, cfg.ClientID, cfg.ClientSecret = idp.URL, "taskroll-client", "s3cret"
	cfg.State = stateDir(data)
	if _, err := store.AddUser(db.Identity{Issuer: idp.URL, Subject: "7"}, ""); err != nil {
		t.Fatal(err)
	}
	h, err := web.NewHosted(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(h.Close)
	srv.Config.Handler = h.Handler()
	srv.Start()
	t.Cleanup(srv.Close)

	jar, _ := cookiejar.New(nil)
	browser = &http.Client{Jar: jar}
	res, err := browser.Get(at + "/")
	if err != nil {
		t.Fatal(err)
	}
	page, _ := io.ReadAll(res.Body)
	_ = res.Body.Close()
	_, rest, _ := strings.Cut(string(page), `name="taskroll-token" content="`)
	csrf, _, _ = strings.Cut(rest, `"`)
	status, body := call(t, browser, http.MethodPost, at+"/api/tokens", `{"name":"t"}`, map[string]string{"X-Taskroll-Token": csrf, "Origin": at})
	var made struct{ Token string }
	if err := json.Unmarshal([]byte(body), &made); err != nil || made.Token == "" {
		t.Fatalf("a token: %d %s", status, body)
	}
	return at, browser, csrf, made.Token, all
}

func call(t *testing.T, c *http.Client, method, u, body string, header map[string]string) (int, string) {
	t.Helper()
	r, err := http.NewRequest(method, u, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	r.Header.Set("Content-Type", "application/json")
	for k, v := range header {
		r.Header.Set(k, v)
	}
	res, err := c.Do(r)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	raw, _ := io.ReadAll(res.Body)
	return res.StatusCode, string(raw)
}

// A project the rule denies leaks through no answer of the board or the
// command API, and cannot be told from one that does not exist.
func TestDeniedProjectOverHTTP(t *testing.T) {
	at, browser, csrf, token, all := deniedServer(t, t.TempDir())
	write := map[string]string{"X-Taskroll-Token": csrf, "Origin": at}
	clean := func(what, body string) {
		t.Helper()
		if strings.Contains(body, "HID") || strings.Contains(strings.ToLower(body), "conceal") {
			t.Errorf("%s leaks: %s", what, body)
		}
	}
	for _, path := range []string{
		"/", "/projects/all", "/projects/SHOP", "/projects/SHOP/list", "/api/projects", "/api/meta", "/api/meta?project=SHOP", "/api/items?all=1", "/api/items?all=1&project=SHOP",
		"/api/items?text=conceal&all=1", "/api/items?assignee=me&all=1", "/api/items?blocked=1", "/api/epics", "/api/epics?project=SHOP", "/api/trash", "/api/trash?project=SHOP", "/api/projects/SHOP/holds",
		"/api/items/SHOP-1", "/api/items/SHOP-2", "/api/items/SHOP-3",
	} {
		status, body := call(t, browser, http.MethodGet, at+path, "", nil)
		if status != http.StatusOK {
			t.Errorf("%s: %d %s", path, status, body)
		}
		clean(path, body)
	}
	if _, body := call(t, browser, http.MethodGet, at+"/api/items/SHOP-2", "", nil); !strings.Contains(body, `"ready":false`) || !strings.Contains(body, `"conditions":["work you cannot see"]`) {
		t.Errorf("blocked by what is hidden: %s", body)
	}
	if _, body := call(t, browser, http.MethodGet, at+"/api/items/SHOP-3", "", nil); strings.Contains(body, "dependents") {
		t.Errorf("a hidden dependent: %s", body)
	}

	// Each request, for the hidden project and for one there is not.
	for _, c := range []struct{ method, path, body string }{
		{"GET", "/api/items?project=%s", ""}, {"GET", "/api/meta?project=%s", ""}, {"GET", "/api/epics?project=%s", ""},
		{"GET", "/api/items/%s-2", ""}, {"POST", "/api/items/%s-2/status", `{"status":"done"}`},
		{"POST", "/api/items/%s-2/comments", `{"body":"x"}`}, {"POST", "/api/items/%s-2/edit", `{"title":{"from":"x","to":"y"}}`},
		{"POST", "/api/projects/%s/rename", `{"name":"x"}`}, {"POST", "/api/projects/%s/delete", `{"typed":"%[1]s"}`}, {"GET", "/api/projects/%s/holds", ""},
		{"POST", "/api/items/%s-2/delete", `{}`}, {"POST", "/api/items/%s-1/delete", `{"tasks":2}`}, {"POST", "/api/items/%s-4/delete", `{}`},
		{"POST", "/api/items/%s-2/restore", `{}`}, {"POST", "/api/items/%s-5/restore", `{}`}, {"GET", "/api/items/%s-5", ""}, {"GET", "/api/trash?project=%s", ""},
		{"POST", "/api/epics", `{"project":"%s","title":"x"}`}, {"POST", "/api/items/%s-1/edit", `{"intro":{"from":"","to":"x"}}`},
		{"POST", "/api/tasks", `{"project":"%s","epic":"%[1]s-1","title":"x"}`}, {"GET", "/api/items?assignee=me&project=%s", ""},
		{"POST", "/api/tasks", `{"project":"%s","epic":"%[1]s-1","title":"x","assignee":"nobody"}`}, {"POST", "/api/items/%s-2/edit", `{"assignee":{"from":"","to":"#1"}}`},
		{"POST", "/api/tasks", `{"project":"SHOP","epic":"%s-1","title":"x"}`},
		{"POST", "/api/tasks", `{"project":"SHOP","epic":"SHOP-1","title":"x","depends":["%s-2"]}`},
		{"POST", "/api/items/SHOP-3/edit", `{"project":{"from":"SHOP","to":"%s"},"epic":{"from":"SHOP-1","to":"%[1]s-1"}}`},
		{"POST", "/api/items/SHOP-3/edit", `{"depends":{"from":[],"to":["%s-2"]}}`},
	} {
		ask := func(key string) (int, string) {
			path, body := c.path, c.body
			if strings.Contains(path, "%") {
				path = fmt.Sprintf(path, key)
			}
			if strings.Contains(body, "%") {
				body = fmt.Sprintf(body, key)
			}
			status, got := call(t, browser, c.method, at+path, body, write)
			return status, strings.ReplaceAll(got, key, "?")
		}
		s1, b1 := ask("HID")
		s2, b2 := ask("NOPE")
		if s1 != s2 || b1 != b2 || s1 < 400 {
			t.Errorf("%s %s %s: %d %s, but %d %s", c.method, c.path, c.body, s1, b1, s2, b2)
		}
	}
	if s1, b1 := call(t, browser, "GET", at+"/api/items/SHOP-4", "", nil); s1 != http.StatusNotFound || strings.TrimSpace(b1) != `{"error":"no item SHOP-4"}` {
		t.Errorf("an item that left: %d %s", s1, b1)
	}

	command := func(args ...string) (int, string) {
		t.Helper()
		body, _ := json.Marshal(web.CommandRequest{Args: args, Project: "SHOP"})
		return call(t, http.DefaultClient, http.MethodPost, at+web.CommandPath, string(body), map[string]string{"Authorization": "Bearer " + token})
	}
	for _, args := range [][]string{
		{"project", "list"}, {"list", "--all"}, {"list", "--all", "--json"}, {"list", "--all", "--json", "--project", "all"}, {"epic", "list", "--project", "all"},
		{"show", "SHOP-1"}, {"show", "SHOP-2"}, {"show", "SHOP-2", "--json"}, {"show", "SHOP-3"}, {"trash"}, {"trash", "--project", "all"}, {"trash", "--json"}, {"velocity"}, {"burndown"}, {"edit", "--help"}, {"add", "--help"},
	} {
		status, body := command(args...)
		if status != http.StatusOK {
			t.Errorf("%v: %d %s", args, status, body)
		}
		clean(strings.Join(args, " "), body)
	}
	for _, args := range [][]string{
		{"list", "--project", "?"}, {"list", "--project", "?", "--assignee", "x"}, {"edit", "?-2", "--assignee", "x"}, {"add", "--project", "?", "--epic", "?-1", "--title", "x"}, {"epic", "new", "--project", "?", "--title", "x"},
		{"show", "?-2"}, {"done", "?-2"}, {"edit", "?-2", "--title", "x"}, {"comment", "?-2", "--body", "x"}, {"reorder", "?-2", "--first"}, {"reorder", "SHOP-2", "--before", "?-2"}, {"reorder", "SHOP-1", "--after", "?-1"}, {"list", "--depends-on", "?-2"},
		{"edit", "SHOP-3", "--project", "?", "--epic", "?-1"}, {"edit", "SHOP-3", "--add-depends", "?-2"}, {"edit", "SHOP-2", "--remove-depends", "?-2"}, {"project", "rename", "?", "--name", "x"},
		{"delete", "?-2"}, {"delete", "?-1", "--with-tasks"}, {"restore", "?-5"}, {"show", "?-5"}, {"trash", "--project", "?"}, {"delete", "?"}, {"project", "delete", "?"},
		{"config", "show", "--project", "?"}, {"archive", "--project", "?"}, {"burndown", "--project", "?"}, {"velocity", "--project", "?"},
	} {
		ask := func(key string) (int, string) {
			given := make([]string, len(args))
			for i, a := range args {
				given[i] = strings.ReplaceAll(a, "?", key)
			}
			status, body := command(given...)
			return status, strings.ReplaceAll(body, key, "?")
		}
		s1, b1 := ask("HID")
		s2, b2 := ask("NOPE")
		if s1 != s2 || b1 != b2 || s1 < 400 {
			t.Errorf("%v: %d %s, but %d %s", args, s1, b1, s2, b2)
		}
	}
	// Nothing of that changed the hidden project.
	x, _, err := all.Index("HID")
	if err != nil {
		t.Fatal(err)
	}
	if it, _ := x.Get("HID-2"); it.Status != "todo" || len(it.Comments) != 0 || len(x.List(taskroll.Filter{All: true})) != 3 {
		t.Errorf("%+v", it)
	}
}

// Projects over the board's API.
func TestProjectsOverHTTP(t *testing.T) {
	at, browser, csrf, _, all := deniedServer(t, t.TempDir())
	write := map[string]string{"X-Taskroll-Token": csrf, "Origin": at}
	post := func(path, body string) (int, string) {
		t.Helper()
		return call(t, browser, http.MethodPost, at+path, body, write)
	}
	get := func(path string) string {
		t.Helper()
		status, body := call(t, browser, http.MethodGet, at+path, "", nil)
		if status != http.StatusOK {
			t.Errorf("%s: %d %s", path, status, body)
		}
		return body
	}
	for name, h := range map[string]map[string]string{"no token": {"Origin": at}, "other origin": {"Origin": "https://evil.example", "X-Taskroll-Token": csrf}} {
		for _, path := range []string{"/api/projects", "/api/projects/SHOP/rename"} {
			if status, _ := call(t, browser, http.MethodPost, at+path, `{"key":"API","name":"x"}`, h); status != http.StatusForbidden {
				t.Errorf("%s, %s: %d", path, name, status)
			}
		}
	}
	if status, _ := call(t, http.DefaultClient, http.MethodGet, at+"/api/projects", "", nil); status != http.StatusUnauthorized {
		t.Error("the projects are shown to a stranger")
	}
	for body, want := range map[string]int{
		`{"key":"API","name":"Interfaces","x":1}`: 400, `{"key":"a-i","name":"x"}`: 422, `{"key":"shop","name":"x"}`: 422, `{"key":"all","name":"x"}`: 422, `{"key":"SHOP","name":"x"}`: 422, `{"key":"ALL","name":"x"}`: 422, `{"key":"API","name":""}`: 422,
		`{"key":"API","name":"` + strings.Repeat("x", 70<<10) + `"}`: 400,
	} {
		if status, got := post("/api/projects", body); status != want {
			t.Errorf("%.60s: %d %s", body, status, got)
		}
	}
	if status, body := post("/api/projects", `{"key":"api","name":"Interfaces"}`); status != http.StatusOK || !strings.Contains(body, `{"key":"API","name":"Interfaces"}`) {
		t.Fatalf("%d %s", status, body)
	}
	if status, body := post("/api/projects/API/rename", `{"name":"Calls & co"}`); status != http.StatusOK || !strings.Contains(get("/api/meta?project=API"), `"name":"Calls \u0026 co"`) {
		t.Fatalf("%d %s", status, body)
	}
	if page := get("/projects/API"); !strings.Contains(page, "<title>Calls &amp; co - taskroll</title>") {
		t.Error("the page does not name the project")
	}
	// An address, an id and a key are typed in any case.
	if page := get("/projects/aPi/list"); !strings.Contains(page, "<title>Calls &amp; co - taskroll</title>") {
		t.Errorf("a key in lower case is not found: %s", page)
	}
	for _, path := range []string{"/api/items/sHoP-1", "/api/items?all=1&project=shop&epic=shop-1"} {
		if body := get(path); !strings.Contains(body, `"SHOP-`) {
			t.Errorf("%s: %s", path, body)
		}
	}
	if status, _ := call(t, browser, http.MethodGet, at+"/projects/API/nothing", "", nil); status != http.StatusNotFound {
		t.Errorf("no such view: %d", status)
	}
	if status, body := post("/api/tasks", `{"epic":"SHOP-1","title":"x"}`); status != 404 {
		t.Errorf("a task of no project: %d %s", status, body)
	}
	status, body := post("/api/tasks", `{"project":"SHOP","epic":"SHOP-1","title":"new","component":"api"}`)
	if status != http.StatusOK || !strings.Contains(body, `"id":"SHOP-5"`) || !strings.Contains(body, `"project":"SHOP"`) || !strings.Contains(body, `"url":"`+at+`/SHOP-5"`) {
		t.Fatalf("%d %s", status, body)
	}
	if !strings.Contains(get("/api/meta"), `"components":["api"]`) || !strings.Contains(get("/api/items?component=api"), "SHOP-5") || get("/api/items?component=web") != "[]\n" {
		t.Error("components")
	}
	if status, body = post("/api/items/SHOP-5/edit", `{"component":{"from":"","to":"web"}}`); status != http.StatusConflict {
		t.Errorf("a component somebody changed: %d %s", status, body)
	}
	if status, body = post("/api/projects", `{"key":"OPS","name":"Operations"}`); status != http.StatusOK {
		t.Fatalf("%d %s", status, body)
	}
	if status, body = post("/api/items/SHOP-5/edit", `{"project":{"from":"SHOP","to":"OPS"}}`); status != 422 {
		t.Errorf("a move without an epic: %d %s", status, body)
	}
	p, err := all.Project("OPS")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.CreateEpic("ana", taskroll.NewEpic{Title: "Runs"}); err != nil {
		t.Fatal(err)
	}
	if status, body = post("/api/items/shop-5/edit", `{"project":{"from":"SHOP","to":"OPS"},"epic":{"from":"SHOP-1","to":"OPS-1"}}`); status != 200 || !strings.Contains(body, `"id":"OPS-2"`) {
		t.Fatalf("a move: %d %s", status, body)
	}
	if body := get("/api/items/SHOP-5"); !strings.Contains(body, `"id":"OPS-2"`) || !strings.Contains(body, `"former":["SHOP-5"]`) || !strings.Contains(body, `"project":"OPS"`) {
		t.Errorf("by its old id: %s", body)
	}
	if status, body = post("/api/items/SHOP-5/comments", `{"body":"still here"}`); status != 200 || !strings.Contains(body, `"id":"OPS-2"`) {
		t.Errorf("a comment by its old id: %d %s", status, body)
	}
	if status, body = post("/api/items/SHOP-5/edit", `{"project":{"from":"SHOP","to":"SHOP"},"epic":{"from":"OPS-1","to":"SHOP-1"}}`); status != http.StatusConflict {
		t.Errorf("a move somebody made first: %d %s", status, body)
	}
}

// Epics made and changed on the board.
func TestEpicsOverHTTP(t *testing.T) {
	data := t.TempDir()
	at, browser, csrf, _, all := deniedServer(t, data)
	write := map[string]string{"X-Taskroll-Token": csrf, "Origin": at}
	post := func(path, body string) (int, string) {
		t.Helper()
		return call(t, browser, http.MethodPost, at+path, body, write)
	}
	for name, h := range map[string]map[string]string{
		"no token": {"Origin": at}, "a wrong token": {"Origin": at, "X-Taskroll-Token": "x"}, "another origin": {"Origin": "https://evil.example", "X-Taskroll-Token": csrf},
	} {
		if status, _ := call(t, browser, http.MethodPost, at+"/api/epics", `{"project":"SHOP","title":"x"}`, h); status != http.StatusForbidden {
			t.Errorf("%s: %d", name, status)
		}
	}
	if status, _ := call(t, http.DefaultClient, http.MethodPost, at+"/api/epics", `{"project":"SHOP","title":"x"}`, write); status != http.StatusUnauthorized {
		t.Errorf("a stranger: %d", status)
	}
	for body, want := range map[string]int{
		`{"project":"SHOP","title":""}`: 422, `{"project":"SHOP","title":" "}`: 422, `{"project":"SHOP","title":"a\nb"}`: 422, `{"project":"SHOP"}`: 422,
		`{"project":"NOPE","title":"x"}`: 404, `{"project":"HID","title":"x"}`: 404, `{"title":"x"}`: 404,
		`{"project":"SHOP","title":"x","intro":"Why.\n- [ ] a task"}`: 422, `{"project":"SHOP","title":"x","slug":"x"}`: 400,
		`{"project":"SHOP","title":"` + strings.Repeat("x", 600<<10) + `"}`: 400,
	} {
		if status, got := post("/api/epics", body); status != want {
			t.Errorf("%.70s: %d %s", body, status, got)
		}
	}
	status, body := post("/api/epics", `{"project":"SHOP","title":" Payments ","intro":"Why:\r\n\r\n- cards\n- refunds\n"}`)
	var made web.Epic
	if err := json.Unmarshal([]byte(body), &made); err != nil || status != http.StatusOK || made.ID != "SHOP-5" || made.Title != "Payments" || made.Project != "SHOP" || made.Intro != "\nWhy:\n\n- cards\n- refunds\n\n" {
		t.Fatalf("%d %s", status, body)
	}
	if status, body = post("/api/tasks", `{"project":"SHOP","epic":"SHOP-5","title":"x"}`); status != http.StatusOK || !strings.Contains(body, `"id":"SHOP-6"`) {
		t.Errorf("a task in it: %d %s", status, body)
	}

	change := func(from, to string) string {
		b, _ := json.Marshal(map[string]any{"intro": map[string]string{"from": from, "to": to}})
		return string(b)
	}
	if status, body = post("/api/items/SHOP-5/edit", `{"title":{"from":"Payments","to":"Paying"}}`); status != http.StatusOK || !strings.Contains(body, `"title":"Paying"`) {
		t.Errorf("a title: %d %s", status, body)
	}
	if status, body = post("/api/items/SHOP-5/edit", change(made.Intro, "Shorter.")); status != http.StatusOK || !strings.Contains(body, `"intro":"\nShorter.\n\n"`) {
		t.Errorf("a description: %d %s", status, body)
	}
	if status, body = post("/api/items/SHOP-5/edit", change(made.Intro, "Mine.")); status != http.StatusConflict || !strings.Contains(body, "Shorter.") {
		t.Errorf("over a newer one: %d %s", status, body)
	}
	if status, _ = post("/api/items/SHOP-5/edit", change("\nShorter.\n\n", "- [x] done")); status != 422 {
		t.Errorf("a task line: %d", status)
	}
	if status, _ = post("/api/items/SHOP-6/edit", change("", "x")); status != 422 {
		t.Errorf("of a task: %d", status)
	}

	raw, err := os.ReadFile(filepath.Join(data, "server", "audit.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	logged := false
	for line := range strings.Lines(string(raw)) {
		var e struct {
			User                       int
			Actor, Via, Project, Error string
			Args                       []string
		}
		if err := json.Unmarshal([]byte(line), &e); err != nil {
			t.Fatal(err)
		}
		if len(e.Args) > 3 && e.Args[0] == "epic" && e.Args[2] == "SHOP-5" {
			logged = e.User == 1 && e.Actor == "robin" && e.Via == "board" && e.Project == "SHOP" && e.Error == "" && e.Args[3] == "--title= Payments "
		}
	}
	if !logged {
		t.Errorf("the log:\n%s", raw)
	}
	x, _, err := all.Index("HID")
	if err != nil {
		t.Fatal(err)
	}
	if n := len(x.Epics()); n != 1 {
		t.Errorf("the hidden project has %d epics", n)
	}
}

// An epic opens with its items, which are its project's to see.
func TestEpicWithItsItemsOverHTTP(t *testing.T) {
	at, browser, csrf, _, _ := deniedServer(t, t.TempDir())
	write := map[string]string{"X-Taskroll-Token": csrf, "Origin": at}
	read := func(id string) web.Row {
		t.Helper()
		status, body := call(t, browser, http.MethodGet, at+"/api/items/"+id, "", nil)
		var row web.Row
		if err := json.Unmarshal([]byte(body), &row); err != nil || status != http.StatusOK {
			t.Fatalf("%s: %d %s", id, status, body)
		}
		if lower := strings.ToLower(body); strings.Contains(lower, "concealed") || strings.Contains(lower, "hid-") {
			t.Errorf("%s tells of a project it may not: %s", id, body)
		}
		return row
	}
	for _, id := range []string{"SHOP-1", "shop-1"} {
		row := read(id)
		var ids []string
		for _, c := range row.Children {
			ids = append(ids, c.ID)
		}
		if row.ID != "SHOP-1" || row.Project != "SHOP" || strings.Join(ids, " ") != "SHOP-2 SHOP-3" || row.Children[0].Ready || !row.Children[1].Ready {
			t.Errorf("%s: %+v", id, row)
		}
	}
	for _, id := range []string{"HID-1", "hid-1"} {
		for path, body := range map[string]string{"": "", "/comments": `{"body":"x"}`, "/edit": `{"title":{"from":"Concealed epic","to":"x"}}`, "/reorder": `{"first":true}`} {
			method, header := http.MethodPost, write
			if path == "" {
				method, header = http.MethodGet, nil
			}
			status, got := call(t, browser, method, at+"/api/items/"+id+path, body, header)
			none, want := call(t, browser, method, at+"/api/items/HID-99"+path, body, header)
			if status != none || status/100 != 4 || strings.ReplaceAll(strings.ToUpper(got), "HID-1", "HID-99") != strings.ToUpper(want) {
				t.Errorf("%s%s: %d %s; of one there is not: %d %s", id, path, status, got, none, want)
			}
		}
	}
	if status, body := call(t, browser, http.MethodPost, at+"/api/items/shop-1/comments", `{"body":"Agreed."}`, write); status != http.StatusOK || !strings.Contains(body, `"author":"robin"`) || !strings.Contains(body, `"children":[`) {
		t.Errorf("a comment: %d %s", status, body)
	}
	if status, _ := call(t, browser, http.MethodPost, at+"/api/items/SHOP-1/comments", `{"body":"x"}`, nil); status != http.StatusForbidden {
		t.Errorf("a comment without the token: %d", status)
	}
}
