package e2e

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// keyedRepo is a repository that goes on with what a server exported, set up
// as a person would: the files, the config, the merge driver.
func keyedRepo(t *testing.T) *repo {
	t.Helper()
	r := newRepo(t)
	if err := os.CopyFS(filepath.Join(r.dir, "docs", "tasks"), os.DirFS(filepath.Join("..", "testdata", "format-2"))); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(r.dir, ".taskroll.json"), []byte(`{"dir":"docs/tasks"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	r.tr("config", "merge-driver")
	r.git("add", "-A")
	r.git("commit", "-qm", "tracker")
	return r
}

// clone is another machine: it sees r's branches only once it fetches.
func (r *repo) clone() *repo {
	r.t.Helper()
	c := &repo{t: r.t, dir: r.t.TempDir(), env: r.env}
	c.git("clone", "-q", r.dir, ".")
	c.tr("config", "merge-driver")
	return c
}

func TestKeyedRepository(t *testing.T) {
	r := keyedRepo(t)
	want(t, r.tr("index", "--check"), "up to date")
	want(t, r.tr("add", "--help"), "--component", "SHOP-3")
	want(t, r.tr("epic", "new", "--title", "More"), "created SHOP-34")
	want(t, r.tr("add", "--epic", "SHOP-34", "--title", "One", "--component", "api"), "**SHOP-35** - One · Component: api")
	want(t, r.tr("new", "debt", "--title", "Slow", "--area", "checkout", "--size", "S", "--body", "Why."), "filed SHOP-36")
	want(t, r.fails("add", "--epic", "SHOP-34", "--title", "x", "--series", "PAY"), "leave --id and --series out")
	want(t, r.fails("epic", "new", "--title", "x", "--slug", "y"), "leave --slug out")
	want(t, r.tr("show", "shop-35"), "epic:       SHOP-34", "component:  api")
	want(t, r.tr("list", "--component", "api"), "1 item(s)")
	want(t, r.tr("edit", "SHOP-35", "--component", "web", "--epic", "SHOP-30"), "updated SHOP-35")
	want(t, r.fails("edit", "SHOP-35", "--project", "API"), "unknown flag")
	want(t, r.fails("project", "list"), "projects are on a server")
	for _, args := range [][]string{{"edit", "SHOP-35", "--assignee", "me"}, {"add", "--epic", "SHOP-34", "--title", "x", "--assignee", "none"}, {"list", "--assignee", "me"}} {
		want(t, r.fails(args...), "no accounts to assign a task to; that takes a server")
	}
	want(t, r.tr("upgrade"), "already format 2")
	want(t, r.fails("upgrade", "--to", "1.2"), "does not change from format 2")
	want(t, r.tr("version"), "2")
	want(t, r.tr("config", "show"), "format 2", "SHOP")
	want(t, r.tr("index", "--check"), "up to date")

	// A tracker of format 1 has none of this.
	old := demoRepo(t)
	want(t, old.fails("add", "--epic", "epic-0-checkout", "--series", "CO", "--title", "x", "--component", "api"), "unknown flag: --component")
	want(t, old.fails("edit", "CO-001", "--assignee", "me"), "that takes a server")
	want(t, old.fails("add", "--epic", "epic-0-checkout", "--series", "CO", "--title", "x", "--assignee", "me"), "that takes a server")
	want(t, old.fails("upgrade", "--to", "2"), "import it into a server")
}

// Two clones give out the same numbers without knowing of each other.
func TestKeyedClonesMerge(t *testing.T) {
	r := keyedRepo(t)
	other := r.clone()
	r.tr("add", "--epic", "SHOP-30", "--title", "Ours")
	r.tr("status", "SHOP-31", "in_progress")
	r.tr("edit", "SHOP-5", "--epic", "SHOP-10")
	r.git("commit", "-qam", "ours")
	other.tr("add", "--epic", "SHOP-30", "--title", "Theirs")
	other.tr("add", "--epic", "SHOP-30", "--title", "After theirs", "--depends", "SHOP-34")
	other.tr("comment", "SHOP-31", "--body", "Hello.")
	other.git("commit", "-qam", "theirs")

	other.git("fetch", "-q")
	out, err := other.cmd("git", "merge", "--no-edit", "origin/main")
	if err == nil {
		t.Fatalf("a number given out twice merged silently:\n%s", out)
	}
	want(t, out, "SHOP-34 was added on both sides")
	other.tr("index")
	other.git("add", "-A")
	other.git("commit", "-qm", "merged")
	want(t, other.tr("index", "--check"), "up to date")
	titles := map[string]row{}
	seen := map[string]bool{}
	for _, x := range other.list("--all") {
		titles[x.Title] = x
		if seen[x.ID] {
			t.Errorf("%s twice", x.ID)
		}
		seen[x.ID] = true
	}
	if titles["Ours"].ID == "" || titles["Theirs"].ID == "" || titles["Ours"].ID == titles["Theirs"].ID {
		t.Errorf("ours %+v, theirs %+v", titles["Ours"], titles["Theirs"])
	}
	if by := titles["After theirs"].BlockedBy; len(by) != 1 || by[0] != titles["Theirs"].ID {
		t.Errorf("after theirs waits for %v, and theirs is %s", by, titles["Theirs"].ID)
	}
	want(t, other.tr("show", "SHOP-31"), "in_progress", "Hello.")
	want(t, other.tr("show", "SHOP-5"), "epic:       SHOP-10")

	// In different epics git sees no conflict; every command does.
	r.git("pull", "-q", "--no-rebase", other.dir, "main")
	third := r.clone()
	r.tr("add", "--epic", "SHOP-1", "--title", "Here")
	r.git("commit", "-qam", "here")
	third.tr("add", "--epic", "SHOP-10", "--title", "There")
	third.git("commit", "-qam", "there")
	_, _ = third.cmd("git", "pull", "--no-rebase", "--no-edit")
	want(t, third.fails("list"), "is also in SHOP-1.jsonl", "next free")
}

// A second project beside the first, from another repository.
func TestProjectsOverTheCommandLine(t *testing.T) {
	server, shop, url, id := servedDemo(t)
	if out, err := shop.login(url, testToken); err != nil {
		t.Fatalf("login: %v\n%s", err, out)
	}
	want(t, shop.tr("project", "new", "API", "--name", "Interfaces"), "created API, Interfaces")
	want(t, shop.fails("project", "new", "API", "--name", "Again"), "is taken")
	want(t, shop.fails("project", "new", "OPS"), "--name")
	want(t, shop.tr("project", "rename", "API", "--name", "Calls"), "now called Calls")
	want(t, shop.tr("project", "list"), "API   Calls\nSHOP  ", "2 project(s)")

	api := newRepo(t)
	api.env = shop.env
	want(t, api.fails("init", "--project", "API"), "give its --server")
	want(t, api.fails("init", "--server", url, "--project", "a-i"), "starting with a letter")
	want(t, api.fails("init", "--server", url, "--project", "API", "--component", "A B"), "lower-case words")
	want(t, api.tr("init", "--server", url, "--project", "api", "--component", "gateway"), "sign in with")
	want(t, api.tr("epic", "new", "--title", "Calls"), "created API-1")
	task := id("CO-005")
	want(t, api.tr("add", "--epic", "API-1", "--title", "Prices", "--depends", task), "**API-2**", "Component: gateway")
	want(t, api.tr("add", "--epic", "API-1", "--title", "None", "--component", ""), "**API-3**")
	want(t, api.tr("add", "--project", "SHOP", "--epic", id("epic-1-catalog"), "--title", "There"), "**SHOP-")
	want(t, api.tr("list"), "2 item(s)")
	want(t, api.tr("list", "--component", "gateway"), "1 item(s)")
	want(t, api.tr("list", "--project", "all", "--text", "There"), "SHOP-")
	want(t, api.fails("list", "--project", "NOPE"), "no project NOPE")
	want(t, api.fails("add", "--epic", "API-1", "--title", "x", "--depends", "SHOP-999"), "no item SHOP-999")
	want(t, api.tr("list", "--blocked"), "API-2")

	// A lookup by id works whatever project the repository names.
	want(t, api.tr("show", task), "dependents: API-2")
	want(t, api.tr("comment", task, "--body", "From the other repository."), task+" has")
	want(t, api.fails("edit", task, "--project", "API"), "name the epic in API")
	want(t, api.tr("edit", task, "--project", "API", "--epic", "API-1", "--component", "gateway"), task+" is now API-4")
	want(t, shop.tr("show", task), "API-4", "formerly:   "+task, "component:  gateway", "it was "+task)
	want(t, shop.tr("list", "--project", "API", "--depends-on", task), "API-2")
	want(t, shop.tr("done", task), "API-4 is done")
	want(t, api.tr("list", "--ready"), "API-2")

	log, err := os.ReadFile(filepath.Join(server.dir, "server", "audit.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	want(t, string(log), `"project":"API","args":["project","new","API"`, `"project":"SHOP","args":["edit","`+task+`"`, `"project":"API","args":["done","`+task+`"`)
	if strings.Contains(string(log), `"project","list"`) {
		t.Error("the log of changes holds reads")
	}
	r, _ := http.NewRequest(http.MethodPost, url+"/api/v1/command", strings.NewReader(`{"args":["list"],"projects":"SHOP"}`))
	r.Header.Set("Authorization", "Bearer "+testToken)
	res, err := http.DefaultClient.Do(r)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	var reply struct{ Error string }
	if err := json.NewDecoder(res.Body).Decode(&reply); err != nil || res.StatusCode != http.StatusBadRequest {
		t.Errorf("an unknown field: %d %+v %v", res.StatusCode, reply, err)
	}
}
