package db

import (
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/hvish/taskroll"
)

func agree(taskroll.Item, int) error { return nil }

func del(t *testing.T, v *View, id string) Deleted {
	t.Helper()
	gone, err := v.Delete("ana", id, agree)
	if err != nil {
		t.Fatal(err)
	}
	return gone
}

func restore(t *testing.T, v *View, id string) Deleted {
	t.Helper()
	back, err := v.Restore(id)
	if err != nil {
		t.Fatal(err)
	}
	return back
}

// dump is every row of the tables of version 1, in the columns it had, but
// for a position its place in the file, and what is in the trash.
func dump(t *testing.T, s *sql.DB) string {
	t.Helper()
	var b strings.Builder
	order, trash, deletions := "position", "''", `SELECT 'deletion', '', '', '', '' WHERE 0`
	if version(t, s) > 1 {
		trash, deletions = "ifnull(deletion, '')", `SELECT 'deletion', id, item, at, by FROM deletion ORDER BY id`
	}
	if version(t, s) > 2 {
		order = "rank"
	}
	for _, q := range []string{
		`SELECT 'project', id, key, next, settings FROM project ORDER BY id`, `SELECT 'file', id, project, name, '' FROM file ORDER BY id`,
		`SELECT 'item', id, project || ' ' || ifnull(file || ' ' || row_number() OVER (PARTITION BY file ORDER BY ` + order + `), '-') || ' ' || open || ' ' || ` + trash + `, key, record FROM item ORDER BY id`,
		deletions, `SELECT 'issued', key, item, '', '' FROM issued ORDER BY key`, `SELECT 'ref', item, key, depends, '' FROM ref ORDER BY item, key, depends`,
		`SELECT 'archive', id, project, name, line FROM archive ORDER BY id`, `SELECT 'last', name, seq, '', '' FROM sqlite_sequence WHERE name <> 'deletion' ORDER BY name`,
	} {
		rows, err := s.Query(q)
		if err != nil {
			t.Fatal(err)
		}
		for rows.Next() {
			var c [5]sql.NullString
			if err := rows.Scan(&c[0], &c[1], &c[2], &c[3], &c[4]); err != nil {
				t.Fatal(err)
			}
			fmt.Fprintln(&b, c)
		}
		if err := errors.Join(rows.Err(), rows.Close()); err != nil {
			t.Fatal(err)
		}
	}
	return b.String()
}

func version(t *testing.T, s *sql.DB) (v int) {
	t.Helper()
	if err := s.QueryRow(`PRAGMA user_version`).Scan(&v); err != nil {
		t.Fatal(err)
	}
	return v
}

// sound checks what the database itself can, and that every id leads
// somewhere it may.
func sound(t *testing.T, d *DB) {
	t.Helper()
	var broken, loose int
	var ok string
	if err := d.sql.QueryRow(`SELECT (SELECT count(*) FROM pragma_foreign_key_check), (SELECT integrity_check FROM pragma_integrity_check),
		(SELECT count(*) FROM issued WHERE item IS NULL AND substr(key, 1, instr(key, '-') - 1) NOT IN (SELECT key FROM project))
		+ (SELECT count(*) FROM item WHERE NOT EXISTS (SELECT 1 FROM issued WHERE issued.key = item.key AND issued.item = item.id))
		+ (SELECT count(*) FROM deletion WHERE NOT EXISTS (SELECT 1 FROM item WHERE item.id = deletion.item AND item.deletion = deletion.id))`).Scan(&broken, &ok, &loose); err != nil {
		t.Fatal(err)
	}
	if broken != 0 || ok != "ok" || loose != 0 {
		t.Errorf("the database: %d broken keys, %s, %d loose ends", broken, ok, loose)
	}
}

// oldCopy is a copy of a database in testdata, which the code of that version
// made, with projects of the names there and what it exported them as: v1 is
// from before the trash, and v2, with some in it, from before the sorting.
func oldCopy(t *testing.T, version string) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", version, FileName))
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, FileName), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	return dir
}

func rawOpen(t *testing.T, dir string) *sql.DB {
	t.Helper()
	s, err := sql.Open("sqlite", filepath.Join(dir, FileName))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

// A database of an earlier version, made by the code that wrote it, comes over
// whole.
func TestMigrationLosesNothing(t *testing.T) {
	t.Parallel()
	for _, from := range []string{"v1", "v2", "v3"} {
		t.Run(from, func(t *testing.T) { migrationLosesNothing(t, from) })
	}
}

func migrationLosesNothing(t *testing.T, from string) {
	dir := oldCopy(t, from)
	before := dump(t, rawOpen(t, dir))
	if strings.Count(before, "\n") < 100 {
		t.Fatalf("too little to test with:\n%s", before)
	}
	d, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	if after := dump(t, d.sql); after != before {
		t.Errorf("the rows differ:\n%s\n%s", before, after)
	}
	sound(t, d)
	var assigned int
	if err := d.sql.QueryRow(`SELECT (SELECT count(*) FROM person) + (SELECT count(*) FROM item WHERE assignee IS NOT NULL)`).Scan(&assigned); err != nil || assigned != 0 {
		t.Errorf("%d people or assignees out of nowhere, %v", assigned, err)
	}
	for _, key := range []string{"SHOP", "API", "OPS"} {
		sameTrees(t, tree(t, filepath.Join("testdata", from, key)), tree(t, export(t, d, key)))
	}
	v := d.For("7", anyone)
	if it, x := item(t, v, "SHOP-29"); it.ID != "OPS-3" || !slices.Equal(x.Former(it.ID), []string{"API-5", "SHOP-29"}) {
		t.Errorf("by its first id: %+v, formerly %v", it, x.Former(it.ID))
	}
	del(t, v, "OPS-1")
	restore(t, v, "OPS-1")
	if after := dump(t, d.sql); after != before {
		t.Errorf("deleting and restoring changed something:\n%s\n%s", before, after)
	}
}

func TestMigrationIsAllOrNothing(t *testing.T) {
	for i, from := range []string{"v1", "v2", "v3"} {
		t.Run(from, func(t *testing.T) { migrationIsAllOrNothing(t, from, i+1) })
	}
}

func migrationIsAllOrNothing(t *testing.T, from string, had int) {
	dir := oldCopy(t, from)
	was := migrations
	migrations = append(slices.Clone(migrations), `DELETE FROM archive; SELECT no_such_column`)
	defer func() { migrations = was }()
	s := rawOpen(t, dir)
	before := dump(t, s)
	if d, err := Open(dir); err == nil {
		_ = d.Close()
		t.Fatal("a migration that fails was let through")
	}
	if version(t, s) != had || dump(t, s) != before {
		t.Errorf("version %d, or its rows, changed", version(t, s))
	}
}

// What is in the trash is in nothing that is read, holds nothing up, and
// comes back as it was.
func TestDeleteATask(t *testing.T) {
	t.Parallel()
	d, v := two(t)
	waits := add(t, d, "API", taskroll.NewTask{Title: "waits", Depends: []string{"shop-2 (the first)", "SHOP-3", "a decision"}, Closes: []string{"SHOP-2"}})
	if _, err := mustProject(t, d, "SHOP").Store("ben").Comment("SHOP-2", "kept"); err != nil {
		t.Fatal(err)
	}
	was, _ := item(t, v, waits)

	gone := del(t, v, "shop-2")
	if gone.ID != "SHOP-2" || gone.Type != "task" || gone.Title != "SHOP first" || gone.Epic != "SHOP-1" || gone.Project != "SHOP" || gone.By != "ana" || gone.Tasks != 0 {
		t.Errorf("%+v", gone)
	}
	sound(t, d)
	x, _, err := v.Index("")
	if err != nil {
		t.Fatal(err)
	}
	for _, it := range x.List(taskroll.Filter{All: true}) {
		if it.ID == "SHOP-2" {
			t.Error("it is listed")
		}
	}
	for _, e := range x.Epics() {
		if e.ID == "SHOP-1" && e.Open != 1 {
			t.Errorf("its epic counts %d open", e.Open)
		}
	}
	it, _ := x.Get(waits)
	if ids, prose := x.Blockers(it); !slices.Equal(ids, []string{"SHOP-3"}) || !slices.Equal(prose, []string{"a decision"}) || len(it.Closes) != 0 {
		t.Errorf("%s waits for %v %v, closes %v", waits, ids, prose, it.Closes)
	}
	var deleted *taskroll.DeletedError
	for name, try := range map[string]func() error{
		"read": func() error { return v.On("SHOP-2", func(*taskroll.Project, string) error { return nil }) },
		"move": func() error {
			_, err := v.Move("ana", "SHOP-2", "API", taskroll.Edit{Epic: "API-1"})
			return err
		},
		"delete": func() error { _, err := v.Delete("ana", "SHOP-2", agree); return err },
		"name": func() error {
			_, err := mustProject(t, d, "API").AddTask("ana", taskroll.NewTask{Epic: "API-1", Title: "x", Depends: []string{"SHOP-2"}})
			return err
		},
	} {
		if err := try(); !errors.As(err, &deleted) || deleted.ID != "SHOP-2" || deleted.With != "" || deleted.By != "ana" || !strings.Contains(err.Error(), "restore SHOP-2") {
			t.Errorf("%s: %v", name, err)
		}
	}

	// The others go on, and one that names it keeps doing so unseen.
	title := "waits still"
	if _, err := mustProject(t, d, "API").Edit("ana", waits, taskroll.Edit{Title: &title, Depends: taskroll.ListEdit{Remove: []string{"SHOP-3"}}}); err != nil {
		t.Fatal(err)
	}
	next := add(t, d, "SHOP", taskroll.NewTask{Title: "after"})
	if next != "SHOP-4" {
		t.Errorf("the next id is %s", next)
	}
	moved, err := v.Move("ana", waits, "SHOP", taskroll.Edit{Epic: "SHOP-1"})
	if err != nil || len(moved.Depends) != 1 {
		t.Fatalf("%+v %v", moved, err)
	}
	back := restore(t, v, "SHOP-2")
	if back.ID != "SHOP-2" || back.Tasks != 0 {
		t.Errorf("%+v", back)
	}
	sound(t, d)
	it, x = item(t, v, waits)
	if ids, _ := x.Blockers(it); !slices.Equal(ids, []string{"SHOP-2"}) || !slices.Equal(it.Depends, []string{"SHOP-2 (the first)", "a decision"}) || !slices.Equal(it.Closes, was.Closes) {
		t.Errorf("after the restore %+v waits for %v", it, ids)
	}
	var order []string
	for _, it := range x.List(taskroll.Filter{All: true}) {
		order = append(order, it.ID)
	}
	if want := []string{"SHOP-2", "SHOP-3", "SHOP-4", "SHOP-5"}; !slices.Equal(order, want) {
		t.Errorf("the order is %v", order)
	}
	if it, _ := item(t, v, "SHOP-2"); len(it.Comments) != 1 || it.CreatedBy != "ana" {
		t.Errorf("it came back as %+v", it)
	}
	if _, err := v.Restore("SHOP-2"); err == nil || err.Error() != "SHOP-2 is not in the trash" {
		t.Errorf("twice: %v", err)
	}

	// Nothing else happened to the rows in a plain delete and restore.
	d2, v2 := two(t)
	add(t, d2, "API", taskroll.NewTask{Title: "waits", Depends: []string{"shop-2 (the first)", "SHOP-3", "a decision"}, Closes: []string{"SHOP-2"}})
	same := dump(t, d2.sql)
	del(t, v2, "SHOP-2")
	restore(t, v2, "SHOP-2")
	if after := dump(t, d2.sql); after != same {
		t.Errorf("the rows differ:\n%s\n%s", same, after)
	}
}

// The last in its epic keeps its place too, before what comes after it.
func TestRestoreKeepsThePlace(t *testing.T) {
	t.Parallel()
	d, v := two(t)
	add(t, d, "SHOP", taskroll.NewTask{Title: "last"}) // SHOP-4, whose row is newer than API's
	del(t, v, "SHOP-4")
	if _, err := v.Move("ana", "API-2", "SHOP", taskroll.Edit{Epic: "SHOP-1"}); err != nil { // SHOP-5, an older row
		t.Fatal(err)
	}
	restore(t, v, "SHOP-4")
	_, x := item(t, v, "SHOP-4")
	var order []string
	for _, it := range x.Files[0].Items {
		order = append(order, it.ID)
	}
	if want := []string{"SHOP-2", "SHOP-3", "SHOP-4", "SHOP-5"}; !slices.Equal(order, want) {
		t.Errorf("the order is %v", order)
	}
}

func TestDeleteAnEpic(t *testing.T) {
	t.Parallel()
	d, v := two(t)
	outside := add(t, d, "API", taskroll.NewTask{Title: "waits", Depends: []string{"SHOP-1", "SHOP-3"}})
	del(t, v, "SHOP-2")
	told := -1
	if _, err := v.Delete("ana", "SHOP-1", func(it taskroll.Item, tasks int) error {
		told = tasks
		return errors.New("no")
	}); err == nil || told != 1 {
		t.Errorf("asked about %d tasks: %v", told, err)
	}
	item(t, v, "SHOP-3") // which is still there
	if gone := del(t, v, "SHOP-1"); gone.Tasks != 1 || gone.Type != "epic" || gone.Epic != "" {
		t.Errorf("%+v", gone)
	}
	sound(t, d)
	if x, _, err := v.Index("SHOP"); err != nil || len(x.Epics()) != 0 || len(x.List(taskroll.Filter{All: true})) != 0 {
		t.Errorf("something is left: %v", err)
	}
	if it, x := item(t, v, outside); !x.Ready(it) {
		t.Error("work still waits for it")
	}
	if _, err := mustProject(t, d, "SHOP").AddTask("ana", taskroll.NewTask{Epic: "SHOP-1", Title: "x"}); err == nil {
		t.Error("it took a task")
	}
	if id, err := mustProject(t, d, "SHOP").CreateEpic("ana", taskroll.NewEpic{Title: "Other"}); err != nil || id != "SHOP-4" {
		t.Errorf("%s %v", id, err)
	}
	all, err := v.Trash("shop")
	if err != nil || len(all) != 2 || all[0].ID != "SHOP-1" || all[0].Tasks != 1 || all[0].Held || all[1].ID != "SHOP-2" || !all[1].Held || all[1].Epic != "SHOP-1" {
		t.Errorf("the trash: %+v %v", all, err)
	}
	var with *taskroll.DeletedError
	if err := v.On("SHOP-3", nil); !errors.As(err, &with) || with.With != "SHOP-1" || !strings.Contains(err.Error(), "restore SHOP-1") {
		t.Errorf("one that went with it: %v", err)
	}
	for _, id := range []string{"SHOP-2", "SHOP-3"} {
		if _, err := v.Restore(id); err == nil || !strings.Contains(err.Error(), "restore SHOP-1") {
			t.Errorf("%s without its epic: %v", id, err)
		}
	}
	for name := range tree(t, export(t, d, "SHOP")) {
		if strings.Contains(strings.ToLower(name), "shop-1") {
			t.Errorf("an export has %s of an epic in the trash", name)
		}
	}
	if back := restore(t, v, "SHOP-1"); back.Tasks != 1 {
		t.Errorf("%+v", back)
	}
	sound(t, d)
	item(t, v, "SHOP-3")
	if err := v.On("SHOP-2", nil); !errors.As(err, &with) {
		t.Errorf("the one deleted before came back: %v", err)
	}
	if it, x := item(t, v, outside); x.Ready(it) {
		t.Error("nothing waits for it any more")
	}
	restore(t, v, "SHOP-2")
}

// Whether an epic is done, which work elsewhere waits for, follows what is
// left in it.
func TestDeleteSettlesTheEpic(t *testing.T) {
	t.Parallel()
	d, v := two(t)
	outside := add(t, d, "API", taskroll.NewTask{Title: "waits", Depends: []string{"SHOP-1"}})
	if _, err := mustProject(t, d, "SHOP").Store("ana").SetStatus("SHOP-2", "done", ""); err != nil {
		t.Fatal(err)
	}
	ready := func() bool { it, x := item(t, v, outside); return x.Ready(it) }
	if ready() {
		t.Fatal("the epic is done already")
	}
	del(t, v, "SHOP-3")
	if !ready() {
		t.Error("the epic has nothing open, and is waited for")
	}
	restore(t, v, "SHOP-3")
	if ready() {
		t.Error("the epic has work again, and is not waited for")
	}
}

func TestTrashAndArchive(t *testing.T) {
	t.Parallel()
	d, v := two(t)
	shop := mustProject(t, d, "SHOP")
	if _, err := shop.Store("ana").SetStatus("SHOP-2", "done", ""); err != nil {
		t.Fatal(err)
	}
	del(t, v, "SHOP-3")
	if res, err := shop.Archive("v1", time.Now()); err != nil || res.Epics != 1 {
		t.Fatalf("%+v %v", res, err)
	}
	if _, err := v.Restore("SHOP-3"); err == nil || !strings.Contains(err.Error(), "SHOP-1, which has been archived at v1") {
		t.Errorf("into an archived epic: %v", err)
	}
	var archived *taskroll.ArchivedError
	for _, id := range []string{"SHOP-1", "SHOP-2"} {
		if _, err := v.Delete("ana", id, agree); !errors.As(err, &archived) {
			t.Errorf("deleted %s, which is archived: %v", id, err)
		}
		if _, err := v.Restore(id); err == nil {
			t.Errorf("restored %s", id)
		}
	}
	if h, err := v.Holds("SHOP"); err != nil || h != (Holds{Trashed: 1, Archived: 2}) {
		t.Errorf("%+v %v", h, err)
	}
}

// An export leaves the trash out and gives none of its numbers out again.
func TestExportWithTrash(t *testing.T) {
	t.Parallel()
	d, v := two(t)
	add(t, d, "SHOP", taskroll.NewTask{Title: "waits", Depends: []string{"SHOP-2", "SHOP-3"}})
	last := add(t, d, "SHOP", taskroll.NewTask{Title: "last"})
	del(t, v, "SHOP-2")
	del(t, v, last)
	dir := export(t, d, "SHOP")
	for name, text := range tree(t, dir) {
		if strings.Contains(text, "SHOP first") || strings.Contains(text, "SHOP-2") {
			t.Errorf("%s has what is in the trash: %s", name, text)
		}
	}
	p, err := taskroll.OpenProject(dir)
	if err != nil {
		t.Fatal(err)
	}
	if problems, err := taskroll.ValidateArchive(dir); err != nil || len(problems) > 0 {
		t.Errorf("%v %v", problems, err)
	}
	if id, err := p.NextID(""); err != nil || id != "SHOP-6" {
		t.Errorf("a repository goes on with %s %v", id, err)
	}
	d2 := created(t)
	if _, err := d2.Import("SHOP", dir, "", anyone, nil); err != nil {
		t.Fatal(err)
	}
	if it, x := item(t, d2.For("7", anyone), "SHOP-4"); !slices.Equal(it.Depends, []string{"SHOP-3"}) || x.Ready(it) {
		t.Errorf("%+v", it)
	}
	sameTrees(t, tree(t, dir), tree(t, export(t, d2, "SHOP")))
	if id := add(t, d2, "SHOP", taskroll.NewTask{Title: "x"}); id != "SHOP-6" {
		t.Errorf("the server goes on with %s", id)
	}
}

// The trash of a project an account may not see is not there for it.
func TestHiddenTrash(t *testing.T) {
	t.Parallel()
	d, _ := two(t)
	all := d.For("7", anyone)
	some := d.Board("8", func(_, key string) bool { return key != "SHOP" })
	id := add(t, d, "API", taskroll.NewTask{Title: "waits", Depends: []string{"SHOP-2"}})
	del(t, all, "SHOP-2")
	if it, x := item(t, some.View, id); !x.Ready(it) || len(it.Depends) != 0 {
		t.Errorf("%+v", it)
	}
	title := "y"
	if _, err := some.Move("bo", id, "API", taskroll.Edit{Title: &title}); err != nil {
		t.Fatal(err)
	}
	var none *taskroll.NoItemError
	var noProject *NoProjectError
	if _, err := some.Restore("SHOP-2"); !errors.As(err, &none) {
		t.Error(err)
	}
	if _, err := some.Delete("bo", "SHOP-3", agree); !errors.As(err, &none) {
		t.Error(err)
	}
	if err := some.On("SHOP-2", nil); !errors.As(err, &none) {
		t.Error(err)
	}
	if _, err := some.Trash("SHOP"); !errors.As(err, &noProject) {
		t.Error(err)
	}
	if got, err := some.Trash(""); err != nil || len(got) != 0 {
		t.Errorf("%+v %v", got, err)
	}
	if _, err := some.Holds("SHOP"); !errors.As(err, &noProject) {
		t.Error(err)
	}
	if _, err := some.DeleteProject("SHOP", "SHOP"); !errors.As(err, &noProject) {
		t.Error(err)
	}
	restore(t, all, "SHOP-2")
	if it, _ := item(t, all, id); !slices.Equal(it.Depends, []string{"SHOP-2"}) {
		t.Errorf("an edit by one who does not see it lost the dependency: %+v", it)
	}
}

// Deleting a project leaves nothing that has its key, and nothing else
// changes.
func TestDeleteProject(t *testing.T) {
	t.Parallel()
	d, _ := two(t)
	b := d.Board("7", anyone)
	move := func(id, to string) string {
		t.Helper()
		it, err := b.Move("ana", id, to, taskroll.Edit{Epic: to + "-1"})
		if err != nil {
			t.Fatal(err)
		}
		return it.ID
	}
	left := move("SHOP-2", "API")   // API-4, once SHOP-2
	joined := move("API-2", "SHOP") // SHOP-4, once API-2
	waits := add(t, d, "API", taskroll.NewTask{Title: "waits", Depends: []string{"SHOP-3 (soon)", left, "words on SHOP-3"}, Closes: []string{joined}, Description: "See SHOP-3."})
	lost := add(t, d, "API", taskroll.NewTask{Title: "in the trash", Depends: []string{"SHOP-3"}})
	del(t, b.View, lost)
	shut := add(t, d, "SHOP", taskroll.NewTask{Title: "gone"})
	del(t, b.View, shut)
	for _, key := range []string{"SHOP", "API"} { // API-7 and API-8, which name an item that goes
		p := mustProject(t, d, key)
		over, err := p.CreateEpic("ana", taskroll.NewEpic{Title: "Over"})
		if err != nil {
			t.Fatal(err)
		}
		done, err := p.AddTask("ana", taskroll.NewTask{Epic: over, Title: "done", Closes: []string{"SHOP-3"}})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := p.Store("ana").SetStatus(done.ID, "done", ""); err != nil {
			t.Fatal(err)
		}
		if _, err := p.Archive("v1", time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	kept := export(t, d, "SHOP")
	had, _ := item(t, b.View, left)

	before := dump(t, d.sql)
	for _, typed := range []string{"", "API", "SHO", "SHOP-1"} {
		if _, err := b.DeleteProject("SHOP", typed); err == nil {
			t.Errorf("deleted on typing %q", typed)
		}
	}
	if dump(t, d.sql) != before {
		t.Error("a refusal changed something")
	}
	h, err := b.DeleteProject("shop", " shop ")
	if err != nil || h != (Holds{Epics: 1, Tasks: 2, Trashed: 1, Archived: 2}) {
		t.Fatalf("%+v %v", h, err)
	}
	sound(t, d)
	var n int
	if err := d.sql.QueryRow(`SELECT (SELECT count(*) FROM project WHERE key = 'SHOP') + (SELECT count(*) FROM issued WHERE key LIKE 'SHOP-%') + (SELECT count(*) FROM ref WHERE key LIKE 'SHOP-%')
		+ (SELECT count(*) FROM item WHERE key LIKE 'SHOP-%') + (SELECT count(*) FROM archive WHERE project NOT IN (SELECT id FROM project)) + (SELECT count(*) FROM file WHERE project NOT IN (SELECT id FROM project))`).Scan(&n); err != nil || n != 0 {
		t.Errorf("%d rows are left %v", n, err)
	}
	it, x := item(t, b.View, waits)
	if ids, _ := x.Blockers(it); !slices.Equal(it.Depends, []string{left, "words on SHOP-3"}) || len(it.Closes) != 0 || !slices.Equal(ids, []string{left}) || it.Description != "See SHOP-3." {
		t.Errorf("%+v waits for %v", it, ids)
	}
	if now, x := item(t, b.View, left); len(x.Former(left)) != 0 || !slices.Equal(now.Comments, had.Comments) {
		t.Errorf("what had moved away: %+v, formerly %v", now, x.Former(left))
	}
	restore(t, b.View, lost)
	if it, x := item(t, b.View, lost); len(it.Depends) != 0 || !x.Ready(it) {
		t.Errorf("from the trash, with a reference to nothing: %+v", it)
	}
	var none *taskroll.NoItemError
	for _, id := range []string{"SHOP-1", "SHOP-2", "SHOP-3", shut, "API-2"} {
		if err := b.On(id, nil); !errors.As(err, &none) {
			t.Errorf("%s: %v", id, err)
		}
	}
	if id := add(t, d, "API", taskroll.NewTask{Title: "x"}); id != "API-9" {
		t.Errorf("API goes on with %s", id)
	}

	// The key again, for something else.
	if err := b.NewProject("SHOP", "Another"); err != nil {
		t.Fatal(err)
	}
	if id, err := mustProject(t, d, "SHOP").CreateEpic("ana", taskroll.NewEpic{Title: "New"}); err != nil || id != "SHOP-1" {
		t.Fatalf("%s %v", id, err)
	}
	for i := 2; i < 8; i++ {
		if id := add(t, d, "SHOP", taskroll.NewTask{Title: "new"}); id != fmt.Sprintf("SHOP-%d", i) {
			t.Errorf("number %d is %s", i, id)
		}
	}
	if _, x := item(t, b.View, "SHOP-3"); len(x.Dependents("SHOP-3")) != 0 {
		t.Errorf("the new one is waited for by %v", x.Dependents("SHOP-3"))
	}
	if _, err := b.DeleteProject("SHOP", "SHOP"); err != nil {
		t.Fatal(err)
	}
	// An export taken before is how a deleted project comes back.
	if _, err := d.Import("SHOP", kept, "", anyone, nil); err != nil {
		t.Fatal(err)
	}
	sound(t, d)
	item(t, b.View, joined)
	if id := add(t, d, "SHOP", taskroll.NewTask{Title: "x"}); id != "SHOP-8" {
		t.Errorf("the next one is %s", id)
	}
}

// A former id of a project that is not here goes with the project it leads
// into; one of a project that is stays spent, also beyond what it counted to.
func TestDeleteProjectWithForeignIDs(t *testing.T) {
	t.Parallel()
	d, _ := two(t)
	b := d.Board("7", anyone)
	for _, id := range []string{"API-9", "OLD-4"} {
		if _, err := d.sql.Exec(`INSERT INTO issued SELECT ?, id FROM item WHERE key = 'SHOP-2'`, id); err != nil {
			t.Fatal(err)
		}
	}
	// A reference by a former id is kept with the item it is to, which left.
	waits := add(t, d, "API", taskroll.NewTask{Title: "waits", Depends: []string{"SHOP-3"}})
	left, err := b.Move("ana", "SHOP-3", "API", taskroll.Edit{Epic: "API-1"})
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{`UPDATE item SET record = replace(record, ?1, 'SHOP-3') WHERE key = ?2`, `UPDATE ref SET key = 'SHOP-3' WHERE key = ?1 AND item = (SELECT id FROM item WHERE key = ?2)`} {
		if _, err := d.sql.Exec(q, left.ID, waits); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := b.DeleteProject("SHOP", "SHOP"); err != nil {
		t.Fatal(err)
	}
	sound(t, d)
	if it, _ := item(t, b.View, waits); !slices.Equal(it.Depends, []string{left.ID}) {
		t.Errorf("%s waits for %v", waits, it.Depends)
	}
	var ids []string
	for range 6 {
		ids = append(ids, add(t, d, "API", taskroll.NewTask{Title: "x"}))
	}
	if want := []string{"API-6", "API-7", "API-8", "API-10", "API-11", "API-12"}; !slices.Equal(ids, want) {
		t.Errorf("%v", ids)
	}
	if err := b.NewProject("OLD", "Old"); err != nil {
		t.Fatal(err)
	}
	p := mustProject(t, d, "OLD")
	for i := 1; i < 6; i++ {
		if id, err := p.CreateEpic("ana", taskroll.NewEpic{Title: "x"}); err != nil || id != fmt.Sprintf("OLD-%d", i) {
			t.Errorf("%s %v", id, err)
		}
	}
}

// Whoever opened a project before it was deleted does not write into the one
// that has its key now.
func TestReusedKeyIsAnotherProject(t *testing.T) {
	t.Parallel()
	d, _ := two(t)
	b := d.Board("7", anyone)
	old := mustProject(t, d, "SHOP")
	if _, err := b.DeleteProject("SHOP", "SHOP"); err != nil {
		t.Fatal(err)
	}
	if err := b.NewProject("SHOP", "Another"); err != nil {
		t.Fatal(err)
	}
	if _, err := mustProject(t, d, "SHOP").CreateEpic("ana", taskroll.NewEpic{Title: "New"}); err != nil {
		t.Fatal(err)
	}
	var none *NoProjectError
	if _, err := old.AddTask("ana", taskroll.NewTask{Epic: "SHOP-1", Title: "x"}); !errors.As(err, &none) {
		t.Errorf("a task: %v", err)
	}
	if _, err := old.Store("ana").Comment("SHOP-1", "x"); !errors.As(err, &none) {
		t.Errorf("a comment: %v", err)
	}
	if _, err := old.Index(); !errors.As(err, &none) {
		t.Errorf("a read: %v", err)
	}
}

// Everything at once: each change is made whole or refused, and says why.
func TestDeleteAmongOtherWrites(t *testing.T) {
	t.Parallel()
	d, _ := two(t)
	b := d.Board("7", anyone)
	id := add(t, d, "SHOP", taskroll.NewTask{Title: "busy", Depends: []string{"API-2"}})
	expected := func(err error) bool {
		var item *taskroll.NoItemError
		var project *NoProjectError
		var deleted *taskroll.DeletedError
		return err == nil || errors.As(err, &item) || errors.As(err, &project) || errors.As(err, &deleted) ||
			strings.Contains(err.Error(), "is not in the trash") || strings.Contains(err.Error(), "restore SHOP-1 first") ||
			strings.Contains(err.Error(), "no epic") || strings.Contains(err.Error(), "is taken") || strings.Contains(err.Error(), "is already in")
	}
	run := func(rounds int, all ...func(i int) error) {
		t.Helper()
		var wg sync.WaitGroup
		for _, fn := range all {
			wg.Go(func() {
				for i := range rounds {
					if err := fn(i); !expected(err) {
						t.Error(err)
					}
				}
			})
		}
		wg.Wait()
		sound(t, d)
		if _, _, err := b.Index(""); err != nil {
			t.Error(err)
		}
	}
	comments := 0
	run(12,
		func(int) error { _, err := b.Delete("ana", id, agree); return err },
		func(int) error { _, err := b.Restore(id); return err },
		func(i int) error {
			title := fmt.Sprint("busy ", i)
			return b.On(id, func(p *taskroll.Project, id string) error {
				_, err := p.Edit("ben", id, taskroll.Edit{Title: &title})
				return err
			})
		},
		func(i int) error {
			err := b.On(id, func(p *taskroll.Project, id string) error {
				_, err := p.Store("cay").Comment(id, fmt.Sprint("round ", i))
				return err
			})
			if err == nil {
				comments++
			}
			return err
		},
		func(i int) error {
			to := []string{"API", "SHOP"}[i%2]
			_, err := b.Move("dan", id, to, taskroll.Edit{Epic: to + "-1"})
			return err
		},
		func(int) error { _, err := b.Delete("eve", "SHOP-1", agree); return err },
		func(int) error { _, err := b.Restore("SHOP-1"); return err },
	)
	for _, id := range []string{"SHOP-1", id} {
		if _, err := b.Restore(id); !expected(err) {
			t.Error(err)
		}
	}
	it, _ := item(t, b.View, id)
	said := 0
	for _, c := range it.Comments {
		if c.Author == "cay" {
			said++
		}
	}
	if said != comments {
		t.Errorf("%d comments were taken and %d are there", comments, said)
	}

	// The project goes, and one of the same key comes, under those who write
	// to it, move into it and out of it.
	run(12,
		func(int) error { _, err := b.DeleteProject("SHOP", "SHOP"); return err },
		func(int) error {
			if err := b.NewProject("SHOP", "Again"); err != nil {
				return err
			}
			p, err := b.Project("SHOP")
			if err == nil {
				_, err = p.CreateEpic("ana", taskroll.NewEpic{Title: "E"})
			}
			return err
		},
		func(int) error {
			p, err := b.Project("SHOP")
			if err == nil {
				_, err = p.AddTask("ben", taskroll.NewTask{Epic: "SHOP-1", Title: "x", Depends: []string{"API-3"}})
			}
			return err
		},
		func(int) error {
			_, err := b.Move("dan", "API-3", "SHOP", taskroll.Edit{Epic: "SHOP-1"})
			return err
		},
		func(int) error {
			_, err := b.Move("dan", "SHOP-2", "API", taskroll.Edit{Epic: "API-1"})
			return err
		},
		func(int) error { _, err := b.Delete("eve", "SHOP-2", agree); return err },
	)
	if _, err := b.DeleteProject("SHOP", "SHOP"); !expected(err) {
		t.Error(err)
	}
	sound(t, d)
	x, _, err := b.Index("API")
	if err != nil {
		t.Fatal(err)
	}
	for _, it := range x.List(taskroll.Filter{All: true}) {
		for _, ref := range it.Depends {
			if strings.HasPrefix(ref, "SHOP-") {
				t.Errorf("%s still waits for %s", it.ID, ref)
			}
		}
	}
}
