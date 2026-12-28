package taskroll

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/hvish/taskroll/internal/order"
)

// lines is a file's ids by line.
func lines(t *testing.T, path string) string {
	t.Helper()
	f, err := LoadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, it := range f.Records() {
		out = append(out, it.ID)
	}
	return strings.Join(out, " ")
}

func contents(t *testing.T, dir string) map[string]string {
	t.Helper()
	out := map[string]string{}
	for _, pattern := range []string{"*", "*/*"} {
		paths, err := filepath.Glob(filepath.Join(dir, pattern))
		if err != nil {
			t.Fatal(err)
		}
		for _, p := range paths {
			if raw, err := os.ReadFile(p); err == nil && !strings.Contains(p, ".lock") {
				rel, _ := filepath.Rel(dir, p)
				out[rel] = string(raw)
			}
		}
	}
	return out
}

func changed(a, b map[string]string) (names []string) {
	for name := range b {
		if a[name] != b[name] {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	return names
}

// In a repository a task's line moves, in either format, and nothing else
// changes but what is generated from it.
func TestReorderInARepository(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "tasks")
	if err := os.CopyFS(dir, os.DirFS("examples/demo/docs/tasks")); err != nil {
		t.Fatal(err)
	}
	p, err := OpenProject(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := p.Refresh(); err != nil {
		t.Fatal(err)
	}
	files, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	f := files[0]
	before := contents(t, dir)
	first, second, last := f.Items[0].ID, f.Items[1].ID, f.Items[len(f.Items)-1].ID
	was := lines(t, f.Path)
	if err := p.Reorder(strings.ToLower(last), Place{After: first, Before: second}); err != nil {
		t.Fatal(err)
	}
	want := strings.Replace(strings.TrimSuffix(was, " "+last), first+" ", first+" "+last+" ", 1)
	if have := lines(t, f.Path); have != want {
		t.Errorf("%s, not %s", have, want)
	}
	now := contents(t, dir)
	if names := changed(before, now); !slices.Equal(names, []string{"data/" + filepath.Base(f.Path), "epics/" + EpicFileName(f)}) {
		t.Errorf("changed: %v", names)
	}
	a, b := strings.Split(before["data/"+filepath.Base(f.Path)], "\n"), strings.Split(now["data/"+filepath.Base(f.Path)], "\n")
	slices.Sort(a)
	slices.Sort(b)
	if !slices.Equal(a, b) {
		t.Error("a record changed")
	}
	if err := p.Reorder(last, Place{Last: true}); err != nil {
		t.Fatal(err)
	}
	if names := changed(before, contents(t, dir)); len(names) != 0 {
		t.Errorf("there and back changed %v", names)
	}

	debt := ""
	for _, g := range files {
		if !g.IsEpic() {
			debt = g.Items[0].ID
			break
		}
	}
	for _, c := range []struct {
		id   string
		to   Place
		want string
	}{
		{f.Epic.ID, Place{Last: true}, "epics cannot be sorted in a tracker of format 1"},
		{first, Place{Before: files[1].Items[0].ID}, "is sorted among the tasks of its epic"},
		{first, Place{Before: f.Epic.ID}, "is sorted among the tasks of its epic"},
		{first, Place{Before: first}, "beside itself"},
		{first, Place{After: last, Before: second}, "the order has changed"},
		{first, Place{}, "name the place"},
		{first, Place{Before: "PAY-999"}, "no item PAY-999"},
		{debt, Place{First: true}, "belongs to no epic"},
	} {
		if err := p.Reorder(c.id, c.to); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s %+v: %v", c.id, c.to, err)
		}
	}
	if names := changed(before, contents(t, dir)); len(names) != 0 {
		t.Errorf("a refusal changed %v", names)
	}
}

func epicIDs(t *testing.T, p *Project) string {
	t.Helper()
	s, err := p.Load()
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, f := range s.LiveEpics() {
		ids = append(ids, f.Epic.ID)
	}
	return strings.Join(ids, " ")
}

// Epics of format 2 go by number until they are sorted. That gives each its
// place, and from then on a move changes one record.
func TestReorderEpics(t *testing.T) {
	p := keyed(t)
	ids := strings.Fields(epicIDs(t, p))
	if len(ids) < 2 {
		t.Fatalf("%v", ids)
	}
	last := ids[len(ids)-1]
	if err := p.Reorder(last, Place{First: true}); err != nil {
		t.Fatal(err)
	}
	want := last + " " + strings.Join(ids[:len(ids)-1], " ")
	if have := epicIDs(t, p); have != want {
		t.Errorf("%s, not %s", have, want)
	}
	before := contents(t, p.Dir)
	if err := p.Reorder(last, Place{After: ids[0]}); err != nil {
		t.Fatal(err)
	}
	if names := changed(before, contents(t, p.Dir)); len(names) != 1 || names[0] != "data/"+last+".jsonl" {
		t.Errorf("changed: %v", names)
	}
	fresh, err := p.CreateEpic("ana", NewEpic{Title: "New"})
	if err != nil {
		t.Fatal(err)
	}
	if have := epicIDs(t, p); !strings.HasPrefix(have, ids[0]+" "+last) || !strings.HasSuffix(have, " "+fresh) {
		t.Error(have)
	}
	if err := p.Reorder(fresh, Place{Before: last}); err != nil { // it says no place yet
		t.Fatal(err)
	}
	if have := epicIDs(t, p); !strings.HasPrefix(have, ids[0]+" "+fresh+" "+last) {
		t.Error(have)
	}
}

func TestOrderIsOfAnEpic(t *testing.T) {
	epic := Item{ID: "SHOP-1", Type: TypeEpic, Schema: KeyedSchema, Title: "x", Order: order.Nth(3)}
	if err := epic.Validate(); err != nil {
		t.Error(err)
	}
	for _, bad := range []Item{
		{ID: "SHOP-1", Type: TypeEpic, Schema: KeyedSchema, Title: "x", Order: "first"},
		{ID: "SHOP-1", Type: TypeEpic, Schema: KeyedSchema, Title: "x", Order: "5000000000"},
		{ID: "epic-1-x", Type: TypeEpic, Schema: 1, Title: "x", Order: order.Nth(3)},
		{ID: "SHOP-2", Type: TypeTask, Status: StatusTodo, Title: "x", Order: order.Nth(3)},
	} {
		if bad.Validate() == nil {
			t.Errorf("%+v", bad)
		}
	}
}

// A side that only sorted, and one that only changed or added, are merged
// whole. Two orders are a conflict.
func TestMergeOrder(t *testing.T) {
	a, b, c := task("D-001", "a"), task("D-002", "b"), task("D-003", "c")
	edited := b
	edited.Title = "b, changed"
	base := encodeItems(t, a, b, c)
	for _, x := range []struct {
		name         string
		ours, theirs []byte
		want         string
		conflicts    int
	}{
		{"theirs sorted", encodeItems(t, a, edited, c, task("D-004", "ours")), encodeItems(t, c, a, b), "D-003,D-001,D-002,D-004", 0},
		{"ours sorted", encodeItems(t, c, a, b), encodeItems(t, a, edited, c, task("D-004", "theirs")), "D-003,D-001,D-002,D-004", 0},
		{"both alike", encodeItems(t, c, a, edited), encodeItems(t, c, a, b), "D-003,D-001,D-002", 0},
		{"theirs sorted and left one out", encodeItems(t, a, b, c), encodeItems(t, c, a), "D-003,D-001", 0},
		{"both", encodeItems(t, b, a, c), encodeItems(t, c, a, edited), "D-002,D-001,D-003", 1},
	} {
		res, err := Merge(base, x.ours, x.theirs, MergeOptions{})
		if err != nil {
			t.Fatal(err)
		}
		if have := ids(mergedItems(t, res)); have != x.want || len(res.Conflicts) != x.conflicts {
			t.Errorf("%s: %s %v", x.name, have, res.Conflicts)
		}
		if x.name != "both alike" && !strings.Contains(string(res.Data), "b, changed") && !strings.Contains(x.name, "left") {
			t.Errorf("%s: the change is lost", x.name)
		}
	}
}
