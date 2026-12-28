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

func imported(t *testing.T) (*DB, *taskroll.Project) {
	t.Helper()
	d, err := Create(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	if _, err := d.Import("SHOP", demo); err != nil {
		t.Fatal(err)
	}
	p, err := d.Project("SHOP")
	if err != nil {
		t.Fatal(err)
	}
	return d, p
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

// Every byte that goes in comes out: the records, the settings, the archive
// and the generated files.
func TestImportThenExportIsTheSame(t *testing.T) {
	src := filepath.Join(t.TempDir(), "tasks")
	if err := os.CopyFS(src, os.DirFS(demo)); err != nil {
		t.Fatal(err)
	}
	p, err := taskroll.OpenProject(src)
	if err != nil {
		t.Fatal(err)
	}
	// Something archived, so there is an archive and a tombstone to keep.
	id, err := p.CreateEpic("ana", taskroll.NewEpic{Slug: "past", Title: "Past"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.AddTask("ana", taskroll.NewTask{Epic: id, ID: "OLD-007", Title: "Shipped <long> & ago"}); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Store("ana").SetStatus("OLD-007", "done", ""); err != nil {
		t.Fatal(err)
	}
	if res, err := p.Archive("v1", time.Now()); err != nil || res.Epics == 0 {
		t.Fatalf("%+v %v", res, err)
	}
	want := tree(t, src)

	d, err := Create(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = d.Close() }()
	if _, err := d.Import("SHOP", src); err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(t.TempDir(), "out")
	if err := d.Export("SHOP", dst); err != nil {
		t.Fatal(err)
	}
	have := tree(t, dst)
	for name := range want {
		if have[name] != want[name] {
			t.Errorf("%s differs:\n%q\n%q", name, want[name], have[name])
		}
	}
	if len(have) != len(want) {
		t.Errorf("%d files, want %d", len(have), len(want))
	}
	if err := d.Export("SHOP", dst); err == nil {
		t.Error("an export wrote over a directory")
	}
	// An archived id stays spent.
	q, err := d.Project("SHOP")
	if err != nil {
		t.Fatal(err)
	}
	if n, err := q.NextID("OLD"); err != nil || n != "OLD-008" {
		t.Errorf("next after an archived id: %s %v", n, err)
	}
	if _, err := d.Import("SHOP", src); err == nil {
		t.Error("imported over a project")
	}
}

func TestImportLeavesNothingBehind(t *testing.T) {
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
	if _, err := d.Import("SHOP", src); err == nil || !strings.Contains(err.Error(), "left behind") {
		t.Errorf("an unknown archive file: %v", err)
	}
	if keys, err := d.Keys(); err != nil || len(keys) != 0 {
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
	d, p := imported(t)
	before, from := rowID(t, d, "CAT-003")
	if _, err := p.Edit("ana", "CAT-003", taskroll.Edit{Epic: "epic-2-platform"}); err != nil {
		t.Fatal(err)
	}
	after, to := rowID(t, d, "CAT-003")
	if before != after || from == to {
		t.Errorf("row %d in %s, then %d in %s", before, from, after, to)
	}
}

// A write that fails, wherever it fails, changes nothing.
func TestFailedWriteChangesNothing(t *testing.T) {
	d, p := imported(t)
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
		if err := p.Records.Write(func(f []*taskroll.File) (taskroll.Change, error) { return c.change(f), c.err }); err == nil {
			t.Errorf("%s was saved", name)
		}
	}
	if dump() != before {
		t.Error("a failed write changed something")
	}
}

// Two connections, as two processes would be, lose nothing and share no id.
func TestWritesAtOnce(t *testing.T) {
	d, p := imported(t)
	var file string
	if err := d.sql.QueryRow(`SELECT file FROM pragma_database_list WHERE name = 'main'`).Scan(&file); err != nil {
		t.Fatal(err)
	}
	other, err := Open(filepath.Dir(file))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = other.Close() }()
	q, err := other.Project("SHOP")
	if err != nil {
		t.Fatal(err)
	}
	const n = 30
	ids := make(chan string, n)
	var wg sync.WaitGroup
	for i := range n {
		wg.Go(func() {
			it, err := []*taskroll.Project{p, q}[i%2].AddTask("ana", taskroll.NewTask{Epic: "epic-1-catalog", Series: "CAT", Title: "At once"})
			if err != nil {
				t.Error(err)
			}
			if _, err := p.Index(); err != nil {
				t.Error(err)
			}
			ids <- it.ID
		})
	}
	wg.Wait()
	close(ids)
	seen := map[string]bool{}
	for id := range ids {
		seen[id] = true
	}
	if len(seen) != n {
		t.Errorf("%d different ids for %d tasks", len(seen), n)
	}
}

func TestOpenRefuses(t *testing.T) {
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
	d, _ := imported(t)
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
	dir := filepath.Join(t.TempDir(), "a b?mode=memory#%41")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	d, err := Create(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := d.NewProject("SHOP"); err != nil {
		t.Fatal(err)
	}
	_ = d.Close()
	if d, err = Open(dir); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = d.Close() }()
	if keys, err := d.Keys(); err != nil || len(keys) != 1 {
		t.Errorf("%v %v", keys, err)
	}
}
