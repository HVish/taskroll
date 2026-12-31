package cli

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/hvish/taskroll"
	"github.com/hvish/taskroll/internal/db"
	"github.com/hvish/taskroll/internal/web"
)

type logged struct {
	User                       int
	Actor, Via, Project, Error string
	Args                       []string
}

func readLog(t *testing.T, data string) (all []logged) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(data, "server", "audit.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	for line := range strings.Lines(string(raw)) {
		var e logged
		if err := json.Unmarshal([]byte(line), &e); err != nil {
			t.Fatal(err)
		}
		all = append(all, e)
	}
	return all
}

// Deleting and restoring on the board.
func TestTrashOverHTTP(t *testing.T) {
	data := t.TempDir()
	at, browser, csrf, _, _ := deniedServer(t, data)
	write := map[string]string{"X-Taskroll-Token": csrf, "Origin": at}
	post := func(path, body string, want int) string {
		t.Helper()
		status, got := call(t, browser, http.MethodPost, at+path, body, write)
		if status != want {
			t.Errorf("%s %s: %d %s", path, body, status, got)
		}
		return got
	}
	get := func(path string, want int) string {
		t.Helper()
		status, got := call(t, browser, http.MethodGet, at+path, "", nil)
		if status != want {
			t.Errorf("%s: %d %s", path, status, got)
		}
		return got
	}
	for name, h := range map[string]map[string]string{"no token": {"Origin": at}, "another origin": {"Origin": "https://evil.example", "X-Taskroll-Token": csrf}} {
		for _, path := range []string{"/api/items/SHOP-3/delete", "/api/items/SHOP-3/restore", "/api/projects/SHOP/delete"} {
			if status, _ := call(t, browser, http.MethodPost, at+path, `{}`, h); status != http.StatusForbidden {
				t.Errorf("%s, %s: %d", path, name, status)
			}
		}
	}
	if got := get("/api/trash?project=SHOP", 200); got != "[]\n" {
		t.Error(got)
	}
	if got := post("/api/items/shop-3/delete", `{}`, 200); !strings.Contains(got, `"id":"SHOP-3"`) || !strings.Contains(got, `"by":"robin"`) {
		t.Error(got)
	}
	if got := get("/api/items/shop-3", http.StatusGone); !strings.Contains(got, `"restore":"SHOP-3"`) || !strings.Contains(got, "SHOP-3 was deleted by robin on ") {
		t.Error(got)
	}
	post("/api/items/SHOP-3/comments", `{"body":"x"}`, http.StatusGone)
	post("/api/items/SHOP-3/delete", `{}`, http.StatusGone)
	if got := get("/api/items?all=1", 200) + get("/api/items/SHOP-1", 200); strings.Contains(got, "SHOP-3") {
		t.Errorf("still there: %s", got)
	}
	// The epic goes with as many tasks as the person was told, or not at all.
	for _, body := range []string{`{}`, `{"tasks":2}`} {
		if got := post("/api/items/SHOP-1/delete", body, 422); !strings.Contains(got, "SHOP-1 has 1 tasks now") {
			t.Error(got)
		}
	}
	post("/api/items/SHOP-1/delete", `{"tasks":1}`, 200)
	if got := get("/api/items/SHOP-2", http.StatusGone); !strings.Contains(got, `"restore":"SHOP-1"`) {
		t.Error(got)
	}
	var all []db.Deleted
	if err := json.Unmarshal([]byte(get("/api/trash?project=shop", 200)), &all); err != nil || len(all) != 2 || all[0].ID != "SHOP-1" || all[0].Tasks != 1 || !all[1].Held {
		t.Errorf("%+v %v", all, err)
	}
	if got := post("/api/items/SHOP-3/restore", `{}`, 422); !strings.Contains(got, "the epic SHOP-1") {
		t.Error(got)
	}
	post("/api/items/SHOP-1/restore", `{}`, 200)
	post("/api/items/SHOP-3/restore", `{}`, 200)
	if got := get("/api/items/SHOP-1", 200); !strings.Contains(got, `"id":"SHOP-2"`) || !strings.Contains(got, `"id":"SHOP-3"`) || !strings.Contains(got, `"created_by":"ana"`) {
		t.Error(got)
	}
	for _, path := range []string{"/trash", "/projects/SHOP/trash", "/projects/all/trash"} {
		get(path, 200)
	}

	var lines []string
	for _, e := range readLog(t, data) {
		if e.Error == "" && e.Project == "SHOP" && e.User == 1 && e.Actor == "robin" && e.Via == "board" {
			lines = append(lines, strings.Join(e.Args, " "))
		}
	}
	if want := []string{"delete shop-3 tasks=0", "delete SHOP-1 tasks=1", "restore SHOP-1 tasks=1", "restore SHOP-3 tasks=0"}; !slices.Equal(lines, want) {
		t.Errorf("the log says %q", lines)
	}
}

// A project goes only on the board, by somebody signed in there who typed its
// key. A command comes with a person's token too, from whatever runs it.
func TestOnlyTheBoardDeletesAProject(t *testing.T) {
	data := t.TempDir()
	at, browser, csrf, token, all := deniedServer(t, data)
	write := map[string]string{"X-Taskroll-Token": csrf, "Origin": at}
	there := func(what string) {
		t.Helper()
		if _, err := all.Project("SHOP"); err != nil {
			t.Fatalf("%s: %v", what, err)
		}
	}
	bearer := map[string]string{"Authorization": "Bearer " + token}
	for _, args := range [][]string{
		{"project", "delete", "SHOP"}, {"project", "delete", "shop", "--yes", "--typed=SHOP"}, {"project", "delete"}, {"project", "delete", "--help"}, {"project", "rm", "SHOP"}, {"project", "remove", "SHOP"},
		{"project", "--project", "SHOP", "delete"}, {"delete", "SHOP"}, {"delete", "shop", "--with-tasks"},
	} {
		body, _ := json.Marshal(web.CommandRequest{Args: args, Project: "SHOP"})
		if status, got := call(t, http.DefaultClient, http.MethodPost, at+web.CommandPath, string(body), bearer); status != 422 || !strings.Contains(got, "on the board") && args[1] != "--project" {
			t.Errorf("%v: %d %s", args, status, got)
		}
		there(strings.Join(args, " "))
	}
	if _, ok := any(all).(interface {
		DeleteProject(key, typed string) (db.Holds, error)
	}); ok {
		t.Error("what a command gets can delete a project")
	}
	// Nor does the token work where the board asks.
	for _, h := range []map[string]string{bearer, {"Authorization": "Bearer " + token, "Origin": at, "X-Taskroll-Token": token}} {
		if status, _ := call(t, http.DefaultClient, http.MethodPost, at+"/api/projects/SHOP/delete", `{"typed":"SHOP"}`, h); status != http.StatusUnauthorized {
			t.Errorf("by token: %d", status)
		}
		there("by token")
	}
	// Nor a page that has the session's cookie and not its token.
	for _, h := range []map[string]string{{"Origin": at}, {"Origin": "https://evil.example", "X-Taskroll-Token": csrf}} {
		if status, _ := call(t, browser, http.MethodPost, at+"/api/projects/SHOP/delete", `{"typed":"SHOP"}`, h); status != http.StatusForbidden {
			t.Errorf("%v: %d", h, status)
		}
		there("by another page")
	}
	for _, body := range []string{`{}`, `{"typed":""}`, `{"typed":"SHO"}`, `{"typed":"HID"}`} {
		if status, got := call(t, browser, http.MethodPost, at+"/api/projects/SHOP/delete", body, write); status != 422 || !strings.Contains(got, "type the key SHOP") {
			t.Errorf("%s: %d %s", body, status, got)
		}
		there(body)
	}
	if status, got := call(t, browser, http.MethodGet, at+"/api/projects/shop/holds", "", nil); status != 200 || got != `{"epics":1,"tasks":2,"entries":0,"trashed":0,"archived":0}`+"\n" {
		t.Errorf("%d %s", status, got)
	}
	if status, got := call(t, browser, http.MethodPost, at+"/api/projects/shop/delete", `{"typed":"shop"}`, write); status != 200 || !strings.Contains(got, `"tasks":2`) {
		t.Fatalf("%d %s", status, got)
	}
	if _, err := all.Project("SHOP"); err == nil {
		t.Error("it is still there")
	}
	if status, got := call(t, browser, http.MethodGet, at+"/api/items/SHOP-2", "", nil); status != http.StatusNotFound || !strings.Contains(got, "no item SHOP-2") {
		t.Errorf("%d %s", status, got)
	}
	log := readLog(t, data)
	if e := log[len(log)-1]; e.Project != "SHOP" || e.Actor != "robin" || e.Via != "board" || e.Error != "" || strings.Join(e.Args, " ") != "project delete SHOP epics=1 tasks=2 entries=0 trashed=0 archived=0" {
		t.Errorf("the log says %+v", e)
	}
	refused := 0
	for _, e := range log {
		if e.Via == "command" && strings.Contains(e.Error, "on the board") {
			refused++
		}
	}
	if refused < 8 {
		t.Errorf("the log has %d of the commands refused", refused)
	}
}

func TestTrashByCommand(t *testing.T) {
	data := t.TempDir()
	at, _, _, token, _ := deniedServer(t, data)
	run := func(want int, args ...string) string {
		t.Helper()
		body, _ := json.Marshal(web.CommandRequest{Args: args, Project: "SHOP"})
		status, got := call(t, http.DefaultClient, http.MethodPost, at+web.CommandPath, string(body), map[string]string{"Authorization": "Bearer " + token})
		var reply web.CommandReply
		if err := json.Unmarshal([]byte(got), &reply); err != nil || status != want {
			t.Errorf("%v: %d %s", args, status, got)
		}
		return reply.Output + reply.Error
	}
	says := func(got string, want ...string) {
		t.Helper()
		for _, w := range want {
			if !strings.Contains(got, w) {
				t.Errorf("%q does not say %q", got, w)
			}
		}
	}
	says(run(422, "delete", "SHOP-1"), "SHOP-1 has 2 task(s)", "--with-tasks")
	says(run(200, "delete", "shop-3"), "deleted SHOP-3\n", "restore SHOP-3")
	says(run(422, "show", "SHOP-3"), "was deleted by robin (t)", "restore SHOP-3")
	says(run(422, "edit", "SHOP-2", "--add-depends", "SHOP-3"), "was deleted by")
	says(run(200, "delete", "SHOP-1", "--with-tasks"), "deleted SHOP-1 and its 1 task(s)")
	says(run(200, "trash"), "SHOP-1", "epic", "robin (t)", "and its 1 task(s)", "2 in the trash")
	var all []db.Deleted
	if err := json.Unmarshal([]byte(run(200, "trash", "--json")), &all); err != nil || len(all) != 2 {
		t.Errorf("%+v %v", all, err)
	}
	says(run(422, "restore", "SHOP-3"), "restore SHOP-1 first")
	says(run(422, "restore", "SHOP-2"), "restore SHOP-1")
	says(run(200, "restore", "SHOP-1"), "restored SHOP-1 and its 1 task(s)")
	says(run(200, "restore", "SHOP-3"), "restored SHOP-3\n")
	says(run(422, "restore", "SHOP-3"), "not in the trash")
	run(422, "restore", "SHOP-99")

	var ok []string
	for _, e := range readLog(t, data) {
		if e.Via == "command" && e.Error == "" {
			ok = append(ok, e.Project+": "+strings.Join(e.Args, " "))
		}
		if e.Via == "command" && e.Args[0] == "trash" {
			t.Error("reading the trash is logged as a change")
		}
	}
	if want := []string{"SHOP: delete shop-3 tasks=0", "SHOP: delete SHOP-1 --with-tasks tasks=1", "SHOP: restore SHOP-1 tasks=1", "SHOP: restore SHOP-3 tasks=0"}; !slices.Equal(ok, want) {
		t.Errorf("the log says %q", ok)
	}
}

// Files have Git for this.
func TestNoTrashInARepository(t *testing.T) {
	for _, cmd := range [](func() error){
		func() error { c := (&tracker{}).deleteCmd(); return c.RunE(c, []string{"PAY-001"}) },
		func() error { c := (&tracker{}).restoreCmd(); return c.RunE(c, []string{"PAY-001"}) },
		func() error { c := (&tracker{}).trashCmd(); return c.RunE(c, nil) },
	} {
		if err := cmd(); err == nil || !strings.Contains(err.Error(), "Git") || !strings.Contains(err.Error(), "dropped") {
			t.Errorf("%v", err)
		}
	}
}

// An epic says who made it and when, and takes only what it has.
func TestEditAnEpicByCommand(t *testing.T) {
	_, _, all := newStore(t)
	run := func(args ...string) string {
		t.Helper()
		out, err := served1(t, all, args...)
		if err != nil {
			t.Fatalf("%v: %v", args, err)
		}
		return out
	}
	run("epic", "new", "--title", "Payments")
	var row struct{ taskroll.Item }
	if err := json.Unmarshal([]byte(run("show", "SHOP-1", "--json")), &row); err != nil || row.CreatedBy != "ana" || row.CreatedAt == "" {
		t.Errorf("%+v %v", row, err)
	}
	for _, args := range [][]string{
		{"--size", "M"}, {"--size", ""}, {"--size-note", "x"}, {"--blocker"}, {"--no-blocker"}, {"--component", "api"}, {"--field", "phase=2"}, {"--add-label", "x"},
		{"--add-depends", "a decision"}, {"--add-closes", "x"}, {"--add-note", "x"}, {"--title", "Paying", "--size", "M"},
	} {
		if _, err := served1(t, all, append([]string{"edit", "SHOP-1"}, args...)...); err == nil || !strings.Contains(err.Error(), "SHOP-1 is an epic") {
			t.Errorf("%v: %v", args, err)
		}
	}
	run("edit", "SHOP-1", "--title", "Paying", "--description", "Cards first.")
	if out := run("show", "SHOP-1"); !strings.Contains(out, "Paying") || !strings.Contains(out, "\nCards first.\n") {
		t.Error(out)
	}
	if err := json.Unmarshal([]byte(run("show", "SHOP-1", "--json")), &row); err != nil || row.Intro != "\nCards first.\n\n" || row.Description != "" || row.Size != "" {
		t.Errorf("%+v %v", row, err)
	}
}
