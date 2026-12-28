package cli

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hvish/taskroll"
	"github.com/hvish/taskroll/internal/db"
	"github.com/hvish/taskroll/internal/oidctest"
	"github.com/hvish/taskroll/internal/web"
)

// deniedServer is the server as it is run, but for the rule: the account 7
// may not use the project HID. It returns the board's address, a signed-in
// browser with its write token, and an access token.
func deniedServer(t *testing.T) (at string, browser *http.Client, csrf, token string, all *db.View) {
	t.Helper()
	idp := oidctest.New(t)
	data := t.TempDir()
	store, err := db.Create(data)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	all = store.For("", everything)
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

	srv := httptest.NewUnstartedServer(nil)
	at = "http://" + srv.Listener.Addr().String()
	cfg := hostedConfig(store, at, func(account, key string) bool { return account == "7" && key != "HID" })
	cfg.Issuer, cfg.ClientID, cfg.ClientSecret = idp.URL, "taskroll-client", "s3cret"
	cfg.Accounts, cfg.State = []string{"7"}, filepath.Join(data, "server")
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
	at, browser, csrf, token, all := deniedServer(t)
	write := map[string]string{"X-Taskroll-Token": csrf, "Origin": at}
	clean := func(what, body string) {
		t.Helper()
		if strings.Contains(body, "HID") || strings.Contains(strings.ToLower(body), "conceal") {
			t.Errorf("%s leaks: %s", what, body)
		}
	}
	for _, path := range []string{
		"/", "/projects/all", "/projects/SHOP", "/projects/SHOP/list", "/api/projects", "/api/meta", "/api/meta?project=SHOP", "/api/items?all=1", "/api/items?all=1&project=SHOP",
		"/api/items?text=conceal&all=1", "/api/items?blocked=1", "/api/epics", "/api/epics?project=SHOP",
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
		{"POST", "/api/projects/%s/rename", `{"name":"x"}`},
		{"POST", "/api/tasks", `{"project":"%s","epic":"%[1]s-1","title":"x"}`},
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
		{"show", "SHOP-1"}, {"show", "SHOP-2"}, {"show", "SHOP-2", "--json"}, {"show", "SHOP-3"}, {"velocity"}, {"burndown"}, {"edit", "--help"}, {"add", "--help"},
	} {
		status, body := command(args...)
		if status != http.StatusOK {
			t.Errorf("%v: %d %s", args, status, body)
		}
		clean(strings.Join(args, " "), body)
	}
	for _, args := range [][]string{
		{"list", "--project", "?"}, {"add", "--project", "?", "--epic", "?-1", "--title", "x"}, {"epic", "new", "--project", "?", "--title", "x"},
		{"show", "?-2"}, {"done", "?-2"}, {"edit", "?-2", "--title", "x"}, {"comment", "?-2", "--body", "x"}, {"list", "--depends-on", "?-2"},
		{"edit", "SHOP-3", "--project", "?", "--epic", "?-1"}, {"edit", "SHOP-3", "--add-depends", "?-2"}, {"edit", "SHOP-2", "--remove-depends", "?-2"}, {"project", "rename", "?", "--name", "x"},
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
	at, browser, csrf, _, all := deniedServer(t)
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
		`{"key":"API","name":"Interfaces","x":1}`: 400, `{"key":"api","name":"x"}`: 422, `{"key":"SHOP","name":"x"}`: 422, `{"key":"ALL","name":"x"}`: 422, `{"key":"API","name":""}`: 422,
		`{"key":"API","name":"` + strings.Repeat("x", 70<<10) + `"}`: 400,
	} {
		if status, got := post("/api/projects", body); status != want {
			t.Errorf("%.60s: %d %s", body, status, got)
		}
	}
	if status, body := post("/api/projects", `{"key":"API","name":"Interfaces"}`); status != http.StatusOK || !strings.Contains(body, `{"key":"API","name":"Interfaces"}`) {
		t.Fatalf("%d %s", status, body)
	}
	if status, body := post("/api/projects/API/rename", `{"name":"Calls & co"}`); status != http.StatusOK || !strings.Contains(get("/api/meta?project=API"), `"name":"Calls \u0026 co"`) {
		t.Fatalf("%d %s", status, body)
	}
	if page := get("/projects/API"); !strings.Contains(page, "<title>Calls &amp; co - taskroll</title>") {
		t.Error("the page does not name the project")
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
