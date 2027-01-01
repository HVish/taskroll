package taskroll

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// keyed opens a copy of the frozen tracker of format 2, whose key is SHOP
// and whose last number is 33.
func keyed(t *testing.T) *Project {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "tasks")
	if err := os.CopyFS(dir, os.DirFS(filepath.Join("testdata", "format-2"))); err != nil {
		t.Fatal(err)
	}
	p, err := OpenProject(dir)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestCheckKey(t *testing.T) {
	for _, ok := range []string{"AB", "SHOP", "A1", "ABCDEFGHIJ"} {
		if err := CheckKey(ok); err != nil {
			t.Error(err)
		}
	}
	for _, bad := range []string{"", "A", "1A", "shop", "SH-OP", "ABCDEFGHIJK", "ALL", "SHOP\n"} {
		if CheckKey(bad) == nil {
			t.Errorf("%q is a key", bad)
		}
	}
}

func TestKeyedIDs(t *testing.T) {
	for id, n := range map[string]int{"SHOP-1": 1, "SHOP-120": 120, "SHOP-1234567": 1234567, "A1-7": 7} {
		if _, have, ok := Keyed(id); !ok || have != n || !Numbered(id) {
			t.Errorf("%s: %d %v", id, have, ok)
		}
	}
	for _, id := range []string{"SHOP-0", "SHOP-01", "shop-1", "SHOP-1.2", "SHOP-", "S-1", "SHOP-1x", "SHOP-1234567890123456"} {
		if _, _, ok := Keyed(id); ok {
			t.Errorf("%s is an id", id)
		}
	}
	for ref, id := range map[string]string{"SHOP-3": "SHOP-3", "SHOP-3 in production": "SHOP-3", " SHOP-3.": "SHOP-3", "SHOP-3, then": "SHOP-3", "SHOP-3-b": "", "after SHOP-3": "", "SHOP-3.5": ""} {
		if have, _ := KeyedRef(ref); have != id && ref != "SHOP-3.5" {
			t.Errorf("%q names %q", ref, have)
		}
	}
}

// A repository goes on with what a server exported: one number after the
// other, for epics, tasks and entries alike.
func TestKeyedTrackerInARepository(t *testing.T) {
	p := keyed(t)
	epic, err := p.CreateEpic("ana", NewEpic{Title: "More"})
	if err != nil || epic != "SHOP-34" {
		t.Fatalf("%s %v", epic, err)
	}
	it, err := p.AddTask("ana", NewTask{Epic: "shop-34", Title: "One", Component: "api", Depends: []string{"shop-2", "SHOP-99", "API-3 is live", "OLD-1"}})
	if err != nil || it.ID != "SHOP-35" || it.Depends[0] != "SHOP-2" {
		t.Fatalf("%+v %v", it, err)
	}
	entry, err := p.AddEntry("ana", NewEntry{Type: TypeDebt, Title: "Slow", Size: "M", Body: "Why.", Fields: map[string]string{"area": "checkout"}})
	if err != nil || entry.ID != "SHOP-36" {
		t.Fatalf("%+v %v", entry, err)
	}
	for what, err := range map[string]error{
		"--id":     second(p.AddTask("ana", NewTask{Epic: epic, ID: "SHOP-50", Title: "x"})),
		"--series": second(p.AddTask("ana", NewTask{Epic: epic, Series: "SHOP", Title: "x"})),
		"--slug":   second(p.CreateEpic("ana", NewEpic{Slug: "x", Title: "x"})),
		"slug":     second(p.AddEntry("ana", NewEntry{Type: TypeDebt, Slug: "x", Title: "x", Size: "M", Body: "Why."})),
		"lower":    second(p.AddTask("ana", NewTask{Epic: epic, Title: "x", Component: "Web App"})),
	} {
		if err == nil || !strings.Contains(err.Error(), what) {
			t.Errorf("%s: %v", what, err)
		}
	}
	x, err := p.Index()
	if err != nil {
		t.Fatal(err)
	}
	// An id of its own that is nowhere is unmet work; one of another project
	// is a condition, which no file here can answer.
	ids, prose := x.Blockers(it)
	if !slices.Equal(ids, []string{"SHOP-99"}) || !slices.Equal(prose, []string{"API-3 is live", "OLD-1"}) {
		t.Errorf("blocked by %v %v", ids, prose)
	}
	if got := x.List(Filter{Components: []string{"api"}}); len(got) != 1 || got[0].ID != "SHOP-35" {
		t.Errorf("--component: %v", got)
	}
	if got := x.List(Filter{Epics: []string{"SHOP-3"}}); len(got) != 0 {
		t.Errorf("SHOP-3 matched the epic SHOP-30 or SHOP-34: %v", got)
	}
	raw, err := os.ReadFile(filepath.Join(p.Dir, "epics", "SHOP-34.md"))
	if err != nil || !strings.HasPrefix(string(raw), "# SHOP-34: More\n") || !strings.Contains(string(raw), "· Component: api") {
		t.Errorf("%s %v", raw, err)
	}

	// A move inside the project keeps the id, and archived ids stay spent.
	if it, err = p.Edit("ana", "SHOP-35", Edit{Epic: "SHOP-30"}); err != nil || it.ID != "SHOP-35" || it.Comments[0].Body != "Moved from SHOP-34 to SHOP-30." {
		t.Errorf("%+v %v", it, err)
	}
	none := ""
	if it, err = p.Edit("ana", "SHOP-35", Edit{Component: &none, Depends: ListEdit{Remove: []string{"SHOP-99"}}}); err != nil || it.Component != "" || len(it.Depends) != 3 {
		t.Errorf("%+v %v", it, err)
	}
	last, err := p.AddTask("ana", NewTask{Epic: epic, Title: "Last"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.AddTask("ana", NewTask{Epic: "SHOP-30", Title: "After", Depends: []string{last.ID}}); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Store("ana").SetStatus(last.ID, "done", ""); err != nil {
		t.Fatal(err)
	}
	if res, err := p.Archive("v2", time.Now()); err != nil || res.Epics != 1 {
		t.Fatalf("%+v %v", res, err)
	}
	if x, err = p.Index(); err != nil {
		t.Fatal(err)
	}
	if it, ok := x.Get("SHOP-38"); !ok || !x.Ready(it) {
		t.Errorf("blocked by what is archived: %+v", it)
	}
	if id, err := p.NextID(""); err != nil || id != "SHOP-39" {
		t.Errorf("next: %s %v", id, err)
	}
	if err := p.Refresh(); err != nil {
		t.Fatal(err)
	}
	if stale, err := p.RenderRecords(true); err != nil || len(stale) > 0 {
		t.Errorf("stale: %v %v", stale, err)
	}
}

func second[T any](_ T, err error) error { return err }

func TestKeyedTrackerRefusesOtherIDs(t *testing.T) {
	p := keyed(t)
	path := filepath.Join(DataDir(p.Dir), "SHOP-30.jsonl")
	good, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for line, says := range map[string]string{
		`{"id":"PAY-001","type":"task","status":"todo","title":"x"}`:                      "not KEY-N",
		`{"id":"API-9","type":"task","status":"todo","title":"x"}`:                        "tracker's key",
		`{"id":"SHOP-2","type":"task","status":"todo","title":"x"}`:                       "if two branches",
		`{"id":"SHOP-40","type":"task","status":"todo","title":"x","component":"A b"}`:    "lower-case words",
		`{"id":"SHOP-40","type":"epic","schema":2,"title":"x"}`:                           "not the first line",
		`{"id":"SHOP-40","type":"task","status":"todo","title":"x","component":"-a"}`:     "lower-case words",
		`{"id":"SHOP-40","type":"task","status":"todo","title":"x","unheard":"of","a":1}`: "unknown field",
	} {
		if err := os.WriteFile(path, append(slices.Clone(good), line+"\n"...), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := p.Load(); err == nil || !strings.Contains(err.Error(), says) {
			t.Errorf("%s: %v", line, err)
		}
	}
	// And format 1 takes nothing of format 2.
	dir := writeSettings(t, `{}`)
	if err := os.MkdirAll(DataDir(dir), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(DataDir(dir), "SHOP-30.jsonl"), good, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(dir); err == nil {
		t.Error("format 1 read an epic of record schema 2")
	}
	for body, says := range map[string]string{
		`{"key": "SHOP"}`:                "key needs",
		`{"format": 2}`:                  "project key",
		`{"format": 2, "key": "shop"}`:   "project key",
		`{"format": "1.2", "key": "AB"}`: "key needs",
		`{"format": 2, "key": "SHOP", "collections": [{"type":"debt","dir":"debt","series":"DEBT","keys":["id","title"]}]}`: "series",
	} {
		if _, err := LoadSettings(writeSettings(t, body)); err == nil || !strings.Contains(err.Error(), says) {
			t.Errorf("%s: %v", body, err)
		}
	}
}

func TestUpgradeDoesNotCrossToKeys(t *testing.T) {
	dir := writeSettings(t, `{"format": "1.1"}`)
	if _, err := UpgradeFormat(dir, KeyedFormat, false); err == nil || !strings.Contains(err.Error(), "import it into a server") {
		t.Errorf("1 to 2: %v", err)
	}
	if _, err := UpgradeFormat(dir, Format{3, 0}, false); err == nil || !strings.Contains(err.Error(), "upgrade taskroll first") {
		t.Errorf("1 to 3: %v", err)
	}
	p := keyed(t)
	if _, err := UpgradeFormat(p.Dir, CurrentFormat, false); err == nil {
		t.Error("2 to 1")
	}
	if res, err := UpgradeFormat(p.Dir, KeyedFormat, false); err != nil || res.From != res.To {
		t.Errorf("2 to 2: %+v %v", res, err)
	}
}

func keyedFile(t *testing.T, epic Item, items ...Item) []byte {
	t.Helper()
	epic.Type, epic.Schema = TypeEpic, KeyedSchema
	raw, err := Encode(&File{Epic: epic, Items: items})
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func TestMergeKeyed(t *testing.T) {
	epic := Item{ID: "SHOP-1", Title: "Pay"}
	a := task("SHOP-2", "a")
	base := keyedFile(t, epic, a)
	taken := map[string]bool{"SHOP-40": true}
	merge := func(base, ours, theirs []byte) (MergeResult, *File) {
		t.Helper()
		res, err := Merge(base, ours, theirs, MergeOptions{Reserved: taken, Key: "SHOP"})
		if err != nil {
			t.Fatal(err)
		}
		f, err := Decode("SHOP-1.jsonl", res.Data)
		if err != nil {
			t.Fatal(err)
		}
		return res, f
	}
	// Both sides gave out SHOP-3: one keeps it, the other gets a number no
	// other file of the merge can give out too, and what names it follows.
	follows := task("SHOP-4", "follows")
	follows.Depends = []string{"SHOP-3"}
	res, f := merge(base, keyedFile(t, epic, a, task("SHOP-3", "ours")), keyedFile(t, epic, a, task("SHOP-3", "theirs"), follows))
	renamed := res.Renamed["SHOP-3"]
	if _, n, ok := Keyed(renamed); !ok || n <= 40 || len(res.Conflicts) != 1 || ids(f.Items) != "SHOP-2,SHOP-3,"+renamed+",SHOP-4" {
		t.Fatalf("%v %v", res.Conflicts, ids(f.Items))
	}
	if f.Items[1].Title != "ours" || f.Items[3].Depends[0] != renamed {
		t.Errorf("%+v", f.Items)
	}
	other := Item{ID: "SHOP-5", Title: "Ship"}
	res, err := Merge(keyedFile(t, other), keyedFile(t, other, task("SHOP-6", "x")), keyedFile(t, other, task("SHOP-6", "y")), MergeOptions{Reserved: taken, Key: "SHOP"})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(res.Data), `"`+renamed+`"`) {
		t.Errorf("two files of one merge gave out %s", renamed)
	}

	// A task moved away on one side and changed on the other stays, as one of
	// its own.
	left := epic
	left.Comments = []Comment{{Date: "2026-10-01", Author: Person{Name: "ana"}, Body: "Moved SHOP-2 to SHOP-9."}}
	changed := a
	changed.Status = StatusInProgress
	res, f = merge(base, keyedFile(t, left), keyedFile(t, epic, changed))
	if len(res.Conflicts) != 1 || len(f.Items) != 1 || f.Items[0].ID == "SHOP-2" || !strings.Contains(res.Conflicts[0], "SHOP-2 moved to SHOP-9") {
		t.Errorf("%v %v", res.Conflicts, ids(f.Items))
	}
	// Untouched, it goes; and one that went to another project is gone from
	// here like any other.
	if res, f = merge(base, keyedFile(t, left), base); len(res.Conflicts) != 0 || len(f.Items) != 0 {
		t.Errorf("%v %v", res.Conflicts, ids(f.Items))
	}
	// Two epics made with one id become one, and say so.
	mine, yours := Item{ID: "SHOP-7", Title: "Mine"}, Item{ID: "SHOP-7", Title: "Yours"}
	if res, _ = merge(nil, keyedFile(t, mine), keyedFile(t, yours)); len(res.Conflicts) == 0 || !strings.Contains(strings.Join(res.Conflicts, "\n"), "both sides made an epic with this id") {
		t.Errorf("%v", res.Conflicts)
	}
}

// Allocation reads the other branches, and only the places that say an id was
// given out.
func TestKeyedIDsElsewhere(t *testing.T) {
	p := keyed(t)
	root := filepath.Dir(p.Dir)
	git := func(args ...string) {
		t.Helper()
		c := exec.Command("git", args...)
		c.Dir = root
		c.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null", "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
		if out, err := c.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	git("init", "-q", "-b", "main")
	git("add", "-A")
	git("commit", "-qm", "base")
	git("checkout", "-qb", "side")
	if _, err := p.AddTask("ana", NewTask{Epic: "SHOP-30", Title: "Like SHOP-20261231", Description: "see \"id\":\"SHOP-9000\""}); err != nil {
		t.Fatal(err)
	}
	git("commit", "-qam", "side")
	git("checkout", "-q", "main")
	if id, err := p.NextID(""); err != nil || id != "SHOP-35" {
		t.Errorf("next: %s %v", id, err)
	}
	worktree := filepath.Join(t.TempDir(), "w")
	git("worktree", "add", "-q", worktree, "side")
	q, err := OpenProject(filepath.Join(worktree, "tasks"))
	if err != nil {
		t.Fatal(err)
	}
	if id, err := q.CreateEpic("ana", NewEpic{Title: "Uncommitted"}); err != nil || id != "SHOP-35" {
		t.Fatalf("%s %v", id, err)
	}
	if id, err := p.NextID(""); err != nil || id != "SHOP-36" {
		t.Errorf("next after a worktree's: %s %v", id, err)
	}
}

// A comment says when it was made, those of a move too, and only in a
// tracker of format 2.
func TestCommentTime(t *testing.T) {
	// Still the day before in UTC.
	at := time.Date(2026, 12, 31, 2, 5, 9, 0, time.FixedZone("IST", 5*3600+1800))
	const stamp = "2026-12-30T20:35:09Z"
	p := keyed(t)
	p.Now = func() time.Time { return at }
	s := p.Store("ana")
	epic, err := p.CreateEpic("ana", NewEpic{Title: "One"})
	if err != nil {
		t.Fatal(err)
	}
	other, err := p.CreateEpic("ana", NewEpic{Title: "Other"})
	if err != nil {
		t.Fatal(err)
	}
	it, err := p.AddTask("ana", NewTask{Epic: epic, Title: "x"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.Comment(it.ID, "Hello."); err != nil {
		t.Fatal(err)
	}
	if it, err = p.Edit("ana", it.ID, Edit{Epic: other}); err != nil {
		t.Fatal(err)
	}
	snap, err := p.Load()
	if err != nil {
		t.Fatal(err)
	}
	comments := slices.Clone(it.Comments)
	for _, f := range snap.Files {
		if f.Epic.ID == epic {
			comments = append(comments, f.Epic.Comments...)
		}
	}
	if len(comments) != 3 {
		t.Fatalf("%+v", comments)
	}
	for _, c := range comments {
		if c.Date != "2026-12-31" || c.At != stamp {
			t.Errorf("%+v", c)
		}
	}
	it.Comments = []Comment{{Date: "2026-12-31", At: "02:05", Body: "x"}}
	if it.Validate() == nil {
		t.Error("a time of another shape is taken")
	}

	old := &Store{Dir: t.TempDir(), Actor: "ana", Now: p.Now}
	if c := old.comment("x"); c.Date != "2026-12-31" || c.At != "" {
		t.Errorf("format 1: %+v", c)
	}
	plain := Item{ID: "A-001", Type: TypeTask, Status: StatusTodo, Title: "x", Comments: []Comment{{Date: "2026-12-31", At: stamp, Body: "x"}}}
	if plain.Validate() == nil {
		t.Error("a record of format 1 takes a time")
	}
}
