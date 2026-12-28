package db

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/hvish/taskroll"
)

const demo = "../../examples/demo/docs/tasks"

func anyone(string, string) bool { return true }

func created(t *testing.T) *DB {
	t.Helper()
	d, err := Create(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	return d
}

// imported is a database with the demo in it, and what its items are called
// there.
func imported(t *testing.T) (*DB, *taskroll.Project, map[string]string) {
	t.Helper()
	d := created(t)
	res, err := d.Import("SHOP", demo, "", anyone, nil)
	if err != nil {
		t.Fatal(err)
	}
	p, err := d.For("7", anyone).Project("SHOP")
	if err != nil {
		t.Fatal(err)
	}
	ids := map[string]string{}
	for _, id := range res.IDs {
		ids[id[0]] = id[1]
	}
	return d, p, ids
}

func tree(t *testing.T, dir string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := fs.WalkDir(os.DirFS(dir), ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || path == "README.md" {
			return err
		}
		raw, err := os.ReadFile(filepath.Join(dir, path))
		out[path] = string(raw)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// archivedDemo is the demo with something archived, so there is an archive
// and a tombstone to keep.
func archivedDemo(t *testing.T) string {
	t.Helper()
	src := filepath.Join(t.TempDir(), "tasks")
	if err := os.CopyFS(src, os.DirFS(demo)); err != nil {
		t.Fatal(err)
	}
	p, err := taskroll.OpenProject(src)
	if err != nil {
		t.Fatal(err)
	}
	id, err := p.CreateEpic("ana", taskroll.NewEpic{Slug: "past", Title: "Past", Intro: []string{"See OLD-007 and epic-1-catalog."}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.AddTask("ana", taskroll.NewTask{Epic: id, ID: "OLD-007", Title: "Shipped <long> & ago"}); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Store("ana").Comment("OLD-007", "After CAT-004, not XCAT-004 or CAT-004-b."); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Store("ana").SetStatus("OLD-007", "done", ""); err != nil {
		t.Fatal(err)
	}
	if res, err := p.Archive("v1", time.Now()); err != nil || res.Epics == 0 {
		t.Fatalf("%+v %v", res, err)
	}
	return src
}

func export(t *testing.T, d *DB, key string) string {
	t.Helper()
	dst := filepath.Join(t.TempDir(), "out")
	if err := d.Export(key, dst); err != nil {
		t.Fatal(err)
	}
	return dst
}

func sameTrees(t *testing.T, want, have map[string]string) {
	t.Helper()
	for name := range want {
		if have[name] != want[name] {
			t.Errorf("%s differs:\n%q\n%q", name, want[name], have[name])
		}
	}
	if len(have) != len(want) {
		t.Errorf("%d files, want %d", len(have), len(want))
	}
}

// A tracker of format 1 is numbered as documented, and every mention follows.
func TestImportNumbers(t *testing.T) {
	t.Parallel()
	src := archivedDemo(t)
	p, err := taskroll.OpenProject(src)
	if err != nil {
		t.Fatal(err)
	}
	st, err := p.Load()
	if err != nil {
		t.Fatal(err)
	}
	before := tree(t, src)
	d := created(t)
	res, err := d.Import("SHOP", src, "Web shop", anyone, nil)
	if err != nil {
		t.Fatal(err)
	}
	sameTrees(t, before, tree(t, src))

	var order []string
	for _, epics := range []bool{true, false} {
		for _, f := range st.Files {
			if f.IsEpic() == epics {
				for _, it := range f.Records() {
					order = append(order, it.ID)
				}
			}
		}
	}
	order = append(order, "OLD-007") // archived: it has no record any more
	ids := map[string]string{}
	for i, id := range res.IDs {
		if i >= len(order) || id[0] != order[i] || id[1] != fmt.Sprintf("SHOP-%d", i+1) {
			t.Fatalf("id %d is %v", i, id)
		}
		ids[id[0]] = id[1]
	}
	if len(res.IDs) != len(order) || ids[st.Files[0].Items[0].ID] != "SHOP-2" {
		t.Errorf("%d ids for %d items, the first task %s", len(res.IDs), len(order), ids[st.Files[0].Items[0].ID])
	}

	out := export(t, d, "SHOP")
	q, err := taskroll.OpenProject(out)
	if err != nil {
		t.Fatal(err)
	}
	if v := q.Settings.Version(); v != taskroll.KeyedFormat || q.Settings.Key != "SHOP" || q.Settings.Name != "Web shop" {
		t.Errorf("exported as %s, %q, %q", v, q.Settings.Key, q.Settings.Name)
	}
	// Readiness, which follows from the references, is what it was.
	x, err := p.Index()
	if err != nil {
		t.Fatal(err)
	}
	y, err := q.Index()
	if err != nil {
		t.Fatal(err)
	}
	for _, it := range x.List(taskroll.Filter{All: true}) {
		now, ok := y.Get(ids[it.ID])
		if !ok || x.Ready(it) != y.Ready(now) || len(x.Dependents(it.ID)) != len(y.Dependents(now.ID)) {
			t.Errorf("%s as %s: %v", it.ID, now.ID, ok)
		}
	}
	for name, body := range tree(t, out) {
		if !strings.HasPrefix(name, "archive/") {
			continue
		}
		for _, want := range []string{`"id":"` + ids["epic-3-past"] + `"`, "**" + ids["OLD-007"] + "**", "See " + ids["OLD-007"] + " and " + ids["epic-1-catalog"] + "."} {
			if !strings.Contains(body, want) {
				t.Errorf("%s lacks %s:\n%s", name, want, body)
			}
		}
	}
	if _, err := d.Import("SHOP", src, "", anyone, nil); err == nil {
		t.Error("imported over a project")
	}
	// An archived id stays spent.
	at, err := d.For("7", anyone).Project("SHOP")
	if err != nil {
		t.Fatal(err)
	}
	if it, err := at.AddTask("ana", taskroll.NewTask{Epic: ids["epic-1-catalog"], Title: "Next"}); err != nil || it.ID != fmt.Sprintf("SHOP-%d", len(order)+1) {
		t.Errorf("the next id is %s %v", it.ID, err)
	}
}

// Every byte of an export goes in and comes out again: the records, the
// settings, the archive and the generated files.
func TestImportThenExportIsTheSame(t *testing.T) {
	t.Parallel()
	d := created(t)
	if _, err := d.Import("SHOP", archivedDemo(t), "", anyone, nil); err != nil {
		t.Fatal(err)
	}
	out := export(t, d, "SHOP")
	other := created(t)
	if _, err := other.Import("API", out, "", anyone, nil); err == nil || !strings.Contains(err.Error(), "import it as SHOP") {
		t.Errorf("imported under another key: %v", err)
	}
	res, err := other.Import("SHOP", out, "", anyone, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.IDs) != 0 {
		t.Errorf("ids changed: %v", res.IDs)
	}
	sameTrees(t, tree(t, out), tree(t, export(t, other, "SHOP")))
	if err := d.Export("SHOP", out); err == nil {
		t.Error("an export wrote over a directory")
	}
	// Both go on with the same number.
	var next [2]string
	for i, d := range []*DB{d, other} {
		id, err := mustProject(t, d, "SHOP").CreateEpic("ana", taskroll.NewEpic{Title: "Next"})
		if err != nil {
			t.Fatal(err)
		}
		next[i] = id
	}
	if next[0] != next[1] {
		t.Errorf("the next ids are %v", next)
	}
}

func mustProject(t *testing.T, d *DB, key string) *taskroll.Project {
	t.Helper()
	p, err := d.For("7", anyone).Project(key)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// An import that would give a word already in the text a new meaning, or that
// its caller refuses, leaves nothing.
func TestImportRefuses(t *testing.T) {
	t.Parallel()
	src := archivedDemo(t)
	p, err := taskroll.OpenProject(src)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Store("ana").Comment("CAT-004", "Like SHOP-3 in the old tool."); err != nil {
		t.Fatal(err)
	}
	d := created(t)
	if _, err := d.Import("SHOP", src, "", anyone, nil); err == nil || !strings.Contains(err.Error(), "CAT-004 mentions SHOP-3") {
		t.Errorf("a word that is a new id: %v", err)
	}
	if _, err := d.Import("SAV", src, "", anyone, func(Imported) error { return errors.New("no") }); err == nil {
		t.Error("kept what was refused")
	}
	if all, err := d.For("7", anyone).Projects(); err != nil || len(all) != 0 {
		t.Errorf("a failed import left %d projects %v", len(all), err)
	}
	if _, err := d.Import("SAV", src, "", anyone, nil); err != nil {
		t.Errorf("another key: %v", err)
	}
}

func TestImportLeavesNothingBehind(t *testing.T) {
	t.Parallel()
	src := filepath.Join(t.TempDir(), "tasks")
	if err := os.CopyFS(src, os.DirFS(demo)); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(src, "archive"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "archive", "old.md"), []byte("**OLD-001**"), 0o644); err != nil {
		t.Fatal(err)
	}
	d, err := Create(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = d.Close() }()
	if _, err := d.Import("SHOP", src, "", anyone, nil); err == nil || !strings.Contains(err.Error(), "left behind") {
		t.Errorf("an unknown archive file: %v", err)
	}
	if keys, err := d.For("7", anyone).Projects(); err != nil || len(keys) != 0 {
		t.Errorf("a failed import left %v %v", keys, err)
	}
}

func rowID(t *testing.T, d *DB, key string) (id int64, file string) {
	t.Helper()
	if err := d.sql.QueryRow(`SELECT item.id, file.name FROM item JOIN file ON file.id = item.file WHERE item.key = ?`, key).Scan(&id, &file); err != nil {
		t.Fatal(err)
	}
	return id, file
}

func TestItemKeepsItsRow(t *testing.T) {
	t.Parallel()
	d, p, ids := imported(t)
	before, from := rowID(t, d, ids["CAT-003"])
	if _, err := p.Edit("ana", ids["CAT-003"], taskroll.Edit{Epic: ids["epic-2-platform"]}); err != nil {
		t.Fatal(err)
	}
	after, to := rowID(t, d, ids["CAT-003"])
	if before != after || from == to {
		t.Errorf("row %d in %s, then %d in %s", before, from, after, to)
	}
}

// A write that fails, wherever it fails, changes nothing.
func TestFailedWriteChangesNothing(t *testing.T) {
	t.Parallel()
	d, p, _ := imported(t)
	dump := func() string {
		out := filepath.Join(t.TempDir(), "out")
		if err := d.Export("SHOP", out); err != nil {
			t.Fatal(err)
		}
		return fmt.Sprint(tree(t, out))
	}
	before := dump()
	for name, c := range map[string]struct {
		change func([]*taskroll.File) taskroll.Change
		err    error
	}{
		"an error": {func(f []*taskroll.File) taskroll.Change {
			f[0].Items[0].Title = "x"
			return taskroll.Change{Files: f[:1]}
		}, errors.New("boom")},
		"a bad last item": {func(f []*taskroll.File) taskroll.Change {
			f[0].Items[0].Title = "x"
			f[1].Items[len(f[1].Items)-1].Title = ""
			return taskroll.Change{Files: f[:2]}
		}, nil},
		"an id in two files": {func(f []*taskroll.File) taskroll.Change {
			f[1].Items = append(f[1].Items, f[0].Items[0])
			return taskroll.Change{Files: f[:2]}
		}, nil},
	} {
		if err := p.Records.Write(func(w *taskroll.Writing) (taskroll.Change, error) { return c.change(w.Files), c.err }); err == nil {
			t.Errorf("%s was saved", name)
		}
	}
	if dump() != before {
		t.Error("a failed write changed something")
	}
}

// Two connections, as two processes would be, lose nothing and share no id.
func TestWritesAtOnce(t *testing.T) {
	t.Parallel()
	d, p, ids := imported(t)
	var file string
	if err := d.sql.QueryRow(`SELECT file FROM pragma_database_list WHERE name = 'main'`).Scan(&file); err != nil {
		t.Fatal(err)
	}
	other, err := Open(filepath.Dir(file))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = other.Close() }()
	q, err := other.For("7", anyone).Project("SHOP")
	if err != nil {
		t.Fatal(err)
	}
	const n = 30
	got := make(chan string, n)
	var wg sync.WaitGroup
	for i := range n {
		wg.Go(func() {
			it, err := []*taskroll.Project{p, q}[i%2].AddTask("ana", taskroll.NewTask{Epic: ids["epic-1-catalog"], Title: "At once"})
			if err != nil {
				t.Error(err)
			}
			if _, err := p.Index(); err != nil {
				t.Error(err)
			}
			got <- it.ID
		})
	}
	wg.Wait()
	close(got)
	seen := map[string]bool{}
	for id := range got {
		seen[id] = true
	}
	if len(seen) != n {
		t.Errorf("%d different ids for %d tasks", len(seen), n)
	}
}

func TestOpenRefuses(t *testing.T) {
	t.Parallel()
	if _, err := Open(t.TempDir()); !errors.Is(err, ErrNone) {
		t.Errorf("no database: %v", err)
	}
	write := func(raw string) string {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, FileName), []byte(raw), 0o600); err != nil {
			t.Fatal(err)
		}
		return dir
	}
	exec := func(q string) string {
		dir := t.TempDir()
		d, err := Create(dir)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := d.sql.Exec(q); err != nil {
			t.Fatal(err)
		}
		_ = d.Close()
		return dir
	}
	for name, c := range map[string]struct{ dir, says string }{
		"an empty file":     {write(""), "empty"},
		"not a database":    {write(strings.Repeat("not a database ", 100)), "not a database"},
		"someone else's":    {exec(`PRAGMA application_id = 1`), "not a taskroll database"},
		"a newer version's": {exec(`PRAGMA user_version = 99`), "upgrade taskroll"},
	} {
		d, err := Open(c.dir)
		if err == nil {
			_ = d.Close()
		}
		if err == nil || !strings.Contains(err.Error(), c.says) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestDatabaseIsPrivateAndDurable(t *testing.T) {
	t.Parallel()
	d, _, _ := imported(t)
	var file, journal string
	var sync, keys int
	if err := d.sql.QueryRow(`SELECT (SELECT file FROM pragma_database_list WHERE name = 'main'), (SELECT journal_mode FROM pragma_journal_mode),
		(SELECT synchronous FROM pragma_synchronous), (SELECT foreign_keys FROM pragma_foreign_keys)`).Scan(&file, &journal, &sync, &keys); err != nil {
		t.Fatal(err)
	}
	if journal != "delete" || sync != 3 || keys != 1 {
		t.Errorf("journal %s, synchronous %d, foreign keys %d", journal, sync, keys)
	}
	if st, err := os.Stat(file); err != nil || st.Mode().Perm() != 0o600 {
		t.Errorf("mode: %v %v", st.Mode(), err)
	}
	if _, err := Create(filepath.Dir(file)); err == nil {
		t.Error("made a database over another")
	}
}

// A path is a path, whatever a URL would make of it.
func TestOddDirectory(t *testing.T) {
	t.Parallel()
	dir := filepath.Join(t.TempDir(), "a b?mode=memory#%41")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	d, err := Create(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := d.For("7", anyone).NewProject("SHOP", "Shop"); err != nil {
		t.Fatal(err)
	}
	_ = d.Close()
	if d, err = Open(dir); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = d.Close() }()
	if keys, err := d.For("7", anyone).Projects(); err != nil || len(keys) != 1 {
		t.Errorf("%v %v", keys, err)
	}
}
