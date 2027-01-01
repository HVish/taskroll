package taskroll

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// twoEpics is a tracker with epics A (A-001, A-002) and B (B-001).
func twoEpics(t *testing.T) *Project {
	t.Helper()
	dir := t.TempDir()
	for _, f := range []*File{
		{Epic: Item{ID: "epic-0-a", Type: TypeEpic, Schema: SchemaVersion, Title: "A"}, Items: []Item{task("A-001", "one"), task("A-002", "two")}},
		{Epic: Item{ID: "epic-1-b", Type: TypeEpic, Schema: SchemaVersion, Title: "B"}, Items: []Item{task("B-001", "bee")}},
	} {
		f.Path = filepath.Join(DataDir(dir), f.Epic.ID+".jsonl")
		if err := f.Save(); err != nil {
			t.Fatal(err)
		}
	}
	p, err := OpenProject(dir)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestMoveBetweenEpics(t *testing.T) {
	p := twoEpics(t)
	size := "L"
	it, err := p.Edit("ana", "a-002", Edit{Epic: "epic-1-b", Size: &size})
	if err != nil {
		t.Fatal(err)
	}
	if it.ID != "A-002" || it.Size != "L" || len(it.Comments) != 1 || it.Comments[0].Body != "Moved from epic-0-a to epic-1-b." || it.Comments[0].Author.Name != "ana" {
		t.Fatalf("moved: %+v", it)
	}
	x, err := p.Index()
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := x.Get("A-002"); x.EpicOf("A-002") != "epic-1-b" || got.Size != "L" {
		t.Fatalf("A-002 is in %s: %+v", x.EpicOf("A-002"), got)
	}
	read := func(epic string) string {
		raw, err := os.ReadFile(filepath.Join(p.Dir, "epics", epic+".md"))
		if err != nil {
			t.Fatal(err)
		}
		return string(raw)
	}
	if a, b := read("epic-0-a"), read("epic-1-b"); strings.Contains(a, "A-002") || !strings.Contains(b, "**A-002** - two") {
		t.Fatalf("views:\n%s\n%s", a, b)
	}

	// The number stays spent wherever the task lives, for a new task in
	// either epic, and even for the last task of an emptied epic.
	for _, epic := range []string{"epic-0-a", "epic-1-b"} {
		n, err := p.AddTask("ana", NewTask{Epic: epic, Series: "A", Title: "next"})
		if err != nil {
			t.Fatal(err)
		}
		if want := map[string]string{"epic-0-a": "A-003", "epic-1-b": "A-004"}[epic]; n.ID != want {
			t.Errorf("next id in %s: %s, want %s", epic, n.ID, want)
		}
	}
	for _, id := range []string{"A-001", "A-003"} {
		if _, err := p.Edit("ana", id, Edit{Epic: "epic-1-b"}); err != nil {
			t.Fatal(err)
		}
	}
	if n, err := p.AddTask("ana", NewTask{Epic: "epic-0-a", Series: "A", Title: "again"}); err != nil || n.ID != "A-005" {
		t.Errorf("after emptying the epic: %s %v", n.ID, err)
	}
	if _, err := p.AddTask("ana", NewTask{Epic: "epic-0-a", ID: "A-002", Title: "reused"}); err == nil {
		t.Error("the id of a moved task was issued again")
	}
}

func TestMoveRefuses(t *testing.T) {
	p := twoEpics(t)
	if err := p.Store("ana").Mutate(func(files []*File) ([]*File, error) {
		f := &File{Path: filepath.Join(DataDir(p.Dir), "epic-2-old.jsonl"), Epic: Item{ID: "epic-2-old", Type: TypeEpic, Schema: SchemaVersion, Title: "Old", Archived: "v1"}}
		return []*File{f}, nil
	}); err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]struct{ id, epic, says string }{
		"no such epic":  {"A-001", "epic-9-x", "no epic"},
		"where it is":   {"A-001", "epic-0-a", "already in"},
		"archived epic": {"A-001", "epic-2-old", "archived"},
		"an epic":       {"epic-0-a", "epic-1-b", "not a task"},
	} {
		if _, err := p.Edit("ana", c.id, Edit{Epic: c.epic}); err == nil || !strings.Contains(err.Error(), c.says) {
			t.Errorf("%s: %v", name, err)
		}
	}
	x, err := p.Index()
	if err != nil || x.EpicOf("A-001") != "epic-0-a" {
		t.Errorf("a refused move moved: %v", err)
	}
}

func TestEditRules(t *testing.T) {
	p := twoEpics(t)
	str := func(s string) *string { return &s }
	it, err := p.Edit("ana", "A-001", Edit{Depends: ListEdit{Add: []string{"b-001 (the API)", "a sign-off by Finance"}}})
	if err != nil || strings.Join(it.Depends, "|") != "B-001 (the API)|a sign-off by Finance" {
		t.Fatalf("an id is upper-cased, words are not: %v %v", it.Depends, err)
	}
	for name, e := range map[string]Edit{
		"no title":          {Title: str("  ")},
		"two lines":         {Title: str("a\nb")},
		"a size not set up": {Size: str("XXL")},
		"a bad label":       {Labels: ListEdit{Add: []string{"Not A Label"}}},
		"twice":             {Depends: ListEdit{Add: []string{"B-001 (the API)"}}},
		"not there":         {Labels: ListEdit{Remove: []string{"x"}}},
	} {
		if _, err := p.Edit("ana", "A-001", e); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
	changed := errors.New("changed")
	if _, err := p.Edit("ana", "A-001", Edit{Title: str("new"), If: func(it Item, epic string) error {
		if it.Title != "one" || epic != "epic-0-a" {
			t.Errorf("If saw %q in %q", it.Title, epic)
		}
		return changed
	}}); !errors.Is(err, changed) {
		t.Errorf("If did not stop the edit: %v", err)
	}
	if x, err := p.Index(); err != nil {
		t.Fatal(err)
	} else if it, _ := x.Get("A-001"); it.Title != "one" {
		t.Errorf("a refused edit was saved: %q", it.Title)
	}
}
