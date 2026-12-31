package db

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/hvish/taskroll"
)

// two is a database with the projects SHOP and API, an epic each (number 1)
// and the tasks SHOP-2, SHOP-3, API-2 and API-3.
func two(t *testing.T) (*DB, *View) {
	t.Helper()
	d := created(t)
	v := d.For(0, anyone)
	for key, name := range map[string]string{"SHOP": "Web shop", "API": "Interfaces"} {
		if err := v.NewProject(key, name); err != nil {
			t.Fatal(err)
		}
		p := mustProject(t, d, key)
		if _, err := p.CreateEpic("ana", taskroll.NewEpic{Title: key + " epic"}); err != nil {
			t.Fatal(err)
		}
		for _, title := range []string{"first", "second"} {
			add(t, d, key, taskroll.NewTask{Title: key + " " + title})
		}
	}
	return d, v
}

func add(t *testing.T, d *DB, key string, n taskroll.NewTask) string {
	t.Helper()
	n.Epic = key + "-1"
	it, err := mustProject(t, d, key).AddTask("ana", n)
	if err != nil {
		t.Fatal(err)
	}
	return it.ID
}

func item(t *testing.T, v *View, id string) (it taskroll.Item, x *taskroll.Index) {
	t.Helper()
	err := v.On(id, func(p *taskroll.Project, now string) error {
		var err error
		if x, _, err = v.Index(p.Settings.Key); err != nil {
			return err
		}
		var ok bool
		if it, ok = x.Get(now); !ok {
			return fmt.Errorf("%s is not in its project", now)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("%s: %v", id, err)
	}
	return it, x
}

func TestProjects(t *testing.T) {
	t.Parallel()
	d, v := two(t)
	for key, name := range map[string]string{"SHOP": "Again", "shop": "x", "ALL": "x", "A": "x", "TOOLONGAKEY": "x", "NEW": "  "} {
		if err := v.NewProject(key, name); err == nil {
			t.Errorf("made %s %q", key, name)
		}
	}
	if err := v.Rename("SHOP", "Shop & co"); err != nil {
		t.Fatal(err)
	}
	if err := v.Rename("NONE", "x"); err == nil || err.Error() != "no project NONE" {
		t.Errorf("renamed nothing: %v", err)
	}
	all, err := v.Projects()
	if err != nil || len(all) != 2 || all[0].Settings.Key != "API" || all[1].Settings.Name != "Shop & co" {
		t.Errorf("%v %v", all, err)
	}
	if it, _ := item(t, v, "shop-2"); it.Title != "SHOP first" {
		t.Errorf("after a rename: %+v", it)
	}
	// Projects made at once: one of each key, and the items of each count
	// from 1 without a gap.
	var wg sync.WaitGroup
	var mu sync.Mutex
	made := 0
	for range 8 {
		wg.Go(func() {
			if err := d.For(0, anyone).NewProject("ONCE", "Once"); err == nil {
				mu.Lock()
				made++
				mu.Unlock()
			} else if !strings.Contains(err.Error(), "is taken") {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if made != 1 {
		t.Fatalf("%d were made", made)
	}
	if _, err := mustProject(t, d, "ONCE").CreateEpic("ana", taskroll.NewEpic{Title: "E"}); err != nil {
		t.Fatal(err)
	}
	ids := make(chan string, 40)
	for i := range 40 {
		wg.Go(func() { ids <- add(t, d, []string{"ONCE", "SHOP"}[i%2], taskroll.NewTask{Title: "x"}) })
	}
	wg.Wait()
	close(ids)
	seen := map[string]bool{}
	for id := range ids {
		seen[id] = true
	}
	if len(seen) != 40 || !seen["ONCE-21"] || !seen["SHOP-23"] {
		t.Errorf("%d ids: %v", len(seen), seen)
	}
}

func TestIDsArePlainAndOnlyTheServers(t *testing.T) {
	t.Parallel()
	d, _ := two(t)
	p := mustProject(t, d, "SHOP")
	for name, n := range map[string]taskroll.NewTask{"id": {ID: "SHOP-9"}, "series": {Series: "PAY"}} {
		n.Epic, n.Title = "SHOP-1", "x"
		if _, err := p.AddTask("ana", n); err == nil || !strings.Contains(err.Error(), "--"+name) {
			t.Errorf("--%s: %v", name, err)
		}
	}
	if _, err := p.CreateEpic("ana", taskroll.NewEpic{Slug: "x", Title: "x"}); err == nil || !strings.Contains(err.Error(), "--slug") {
		t.Errorf("--slug: %v", err)
	}
	if _, err := d.sql.Exec(`UPDATE project SET next = 1000 WHERE key = 'SHOP'`); err != nil {
		t.Fatal(err)
	}
	if id := add(t, d, "SHOP", taskroll.NewTask{Title: "x"}); id != "SHOP-1000" {
		t.Errorf("after 999: %s", id)
	}
}

func TestMoveToAnotherProject(t *testing.T) {
	t.Parallel()
	d, v := two(t)
	waits := add(t, d, "SHOP", taskroll.NewTask{Title: "waits", Depends: []string{"SHOP-2 in production", "a decision"}, Closes: []string{"SHOP-2"}})
	far := add(t, d, "API", taskroll.NewTask{Title: "far", Depends: []string{"shop-2"}})
	row, _ := rowID(t, d, "SHOP-2")

	if _, err := v.Move("ana", "SHOP-2", "API", taskroll.Edit{}); err == nil || !strings.Contains(err.Error(), "name the epic in API") {
		t.Errorf("without an epic: %v", err)
	}
	if _, err := v.Move("ana", "SHOP-2", "API", taskroll.Edit{Epic: "SHOP-1"}); err == nil {
		t.Error("moved to an epic of its own project")
	}
	if _, err := v.Move("ana", "SHOP-1", "API", taskroll.Edit{Epic: "API-1"}); err == nil {
		t.Error("moved an epic")
	}
	size := "M"
	it, err := v.Move("ana", "SHOP-2", "api", taskroll.Edit{Epic: "API-1", Size: &size})
	if err != nil {
		t.Fatal(err)
	}
	if it.ID != "API-5" || it.Size != "M" {
		t.Errorf("moved as %+v", it)
	}
	if now, _ := rowID(t, d, "API-5"); now != row {
		t.Errorf("row %d became %d", row, now)
	}
	if last := it.Comments[len(it.Comments)-1].Body; last != "Moved from SHOP-1 to API-1; it was SHOP-2." {
		t.Errorf("the task says %q", last)
	}
	if e, _ := item(t, v, "SHOP-1"); e.Comments[len(e.Comments)-1].Body != "Moved SHOP-2 to API-1 as API-5." {
		t.Errorf("the epic says %+v", e.Comments)
	}
	// What named it follows, words and all.
	w, x := item(t, v, waits)
	if !slices.Equal(w.Depends, []string{"API-5 in production", "a decision"}) || !slices.Equal(w.Closes, []string{"API-5"}) {
		t.Errorf("%v %v", w.Depends, w.Closes)
	}
	if ids, prose := x.Blockers(w); !slices.Equal(ids, []string{"API-5"}) || len(prose) != 1 {
		t.Errorf("blocked by %v %v", ids, prose)
	}
	if f, _ := item(t, v, far); !slices.Equal(f.Depends, []string{"API-5"}) {
		t.Errorf("%v", f.Depends)
	}

	// On to a third project and back to the first: every id leads to it, and
	// none is given out again.
	if err := v.NewProject("OPS", "Operations"); err != nil {
		t.Fatal(err)
	}
	if _, err := mustProject(t, d, "OPS").CreateEpic("ana", taskroll.NewEpic{Title: "E"}); err != nil {
		t.Fatal(err)
	}
	if _, err := v.Move("ana", "SHOP-2", "OPS", taskroll.Edit{Epic: "OPS-1"}); err != nil {
		t.Fatal(err)
	}
	if it, err = v.Move("ana", "API-5", "SHOP", taskroll.Edit{Epic: "SHOP-1"}); err != nil || it.ID != "SHOP-5" {
		t.Fatalf("back as %s %v", it.ID, err)
	}
	for _, id := range []string{"SHOP-2", "API-5", "OPS-2", "SHOP-5", "ops-2"} {
		now, x := item(t, v, id)
		if now.ID != "SHOP-5" || !slices.Equal(x.Former(now.ID), []string{"API-5", "OPS-2", "SHOP-2"}) {
			t.Errorf("%s leads to %s, once %v", id, now.ID, x.Former(now.ID))
		}
		if !slices.Equal(x.Dependents("SHOP-5"), []string{waits, far}) {
			t.Errorf("dependents: %v", x.Dependents("SHOP-5"))
		}
	}
	err = v.On("SHOP-2", func(p *taskroll.Project, id string) error {
		_, err := p.Store("ana").SetStatus(id, "done", "")
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if f, x := item(t, v, far); !x.Ready(f) {
		t.Error("still blocked by finished work in another project")
	}
	if id := add(t, d, "OPS", taskroll.NewTask{Title: "next", Depends: []string{"OPS-2"}}); id != "OPS-3" {
		t.Errorf("OPS gave out %s", id)
	}
	if o, _ := item(t, v, "OPS-3"); !slices.Equal(o.Depends, []string{"SHOP-5"}) {
		t.Errorf("a new reference by an old id: %v", o.Depends)
	}
	if _, err := mustProject(t, d, "OPS").AddTask("ana", taskroll.NewTask{Epic: "OPS-1", Title: "x", Depends: []string{"OPS-99"}}); err == nil || !strings.Contains(err.Error(), "no item OPS-99") {
		t.Errorf("a reference to nothing: %v", err)
	}

	// The parts of the server can be exported and imported in any order.
	parts := map[string]string{}
	for _, key := range []string{"SHOP", "API", "OPS"} {
		parts[key] = export(t, d, key)
		p, err := taskroll.OpenProject(parts[key])
		if err != nil {
			t.Fatal(err)
		}
		if _, err := p.Index(); err != nil {
			t.Errorf("%s in a repository: %v", key, err)
		}
	}
	for _, order := range [][]string{{"SHOP", "API", "OPS"}, {"OPS", "API", "SHOP"}} {
		again := created(t)
		for _, key := range order {
			if _, err := again.Import(key, parts[key], "", anyone, nil); err != nil {
				t.Fatalf("%v: %v", order, err)
			}
		}
		for key, dir := range parts {
			sameTrees(t, tree(t, dir), tree(t, export(t, again, key)))
		}
		v := again.For(0, anyone)
		if now, x := item(t, v, "OPS-2"); now.ID != "SHOP-5" || len(x.Dependents("SHOP-5")) != 3 {
			t.Errorf("%v: OPS-2 leads to %s with %v", order, now.ID, x.Dependents("SHOP-5"))
		}
		if id := add(t, again, "API", taskroll.NewTask{Title: "x"}); id != "API-6" {
			t.Errorf("%v: API gave out %s", order, id)
		}
	}
}

// Moves, edits and new tasks at once neither lose nor repeat anything.
func TestMovesAtOnce(t *testing.T) {
	t.Parallel()
	d, v := two(t)
	var wg sync.WaitGroup
	for i := range 12 {
		wg.Go(func() {
			key := []string{"SHOP", "API"}[i%2]
			if _, err := v.Move("ana", "SHOP-3", key, taskroll.Edit{Epic: key + "-1"}); err != nil && !strings.Contains(err.Error(), "already in") {
				t.Error(err)
			}
		})
		wg.Go(func() {
			err := v.On("SHOP-3", func(p *taskroll.Project, id string) error {
				_, err := p.Store("ana").Comment(id, "hello")
				return err
			})
			if err != nil {
				t.Error(err)
			}
		})
		wg.Go(func() { add(t, d, "API", taskroll.NewTask{Title: "x", Depends: []string{"SHOP-3"}}) })
	}
	wg.Wait()
	it, x := item(t, v, "SHOP-3")
	hello := 0
	for _, c := range it.Comments {
		if c.Body == "hello" {
			hello++
		}
	}
	if hello != 12 || len(x.Dependents(it.ID)) != 12 {
		t.Errorf("%s has %d comments and %d dependents", it.ID, hello, len(x.Dependents(it.ID)))
	}
}

// What an account may not see leaks through nothing it is given.
func TestDeniedProjectDoesNotLeak(t *testing.T) {
	t.Parallel()
	d, all := two(t)
	open := add(t, d, "SHOP", taskroll.NewTask{Title: "waits", Depends: []string{"API-2 after review", "SHOP-2"}, Closes: []string{"API-3"}})
	add(t, d, "API", taskroll.NewTask{Title: "secret title", Depends: []string{"SHOP-3"}})
	moved := add(t, d, "SHOP", taskroll.NewTask{Title: "was here"})
	if _, err := all.Move("ana", moved, "API", taskroll.Edit{Epic: "API-1"}); err != nil {
		t.Fatal(err)
	}
	back := add(t, d, "API", taskroll.NewTask{Title: "came over"})
	it, err := all.Move("ana", back, "SHOP", taskroll.Edit{Epic: "SHOP-1"})
	if err != nil {
		t.Fatal(err)
	}
	came := it.ID

	if _, err := d.AddUser(login("eve"), "eve"); err != nil {
		t.Fatal(err)
	}
	v := d.For(1, func(user int, key string) bool { return user == 1 && key == "SHOP" })
	leaks := func(what string, given any) {
		t.Helper()
		raw, err := json.Marshal(given)
		if err != nil {
			t.Fatal(err)
		}
		for _, s := range []string{"API", "secret", "Interfaces"} {
			if strings.Contains(string(raw), s) {
				t.Errorf("%s shows %s: %s", what, s, raw)
			}
		}
	}
	projects, err := v.Projects()
	if err != nil || len(projects) != 1 {
		t.Fatalf("%v %v", projects, err)
	}
	for _, key := range []string{"", "SHOP"} {
		x, in, err := v.Index(key)
		if err != nil || len(in) != 1 {
			t.Fatal(err)
		}
		leaks("the index", x.Files)
		leaks("the epics", x.Epics())
		for _, it := range x.List(taskroll.Filter{All: true}) {
			ids, prose := x.Blockers(it)
			leaks("the links of "+it.ID, []any{ids, prose, x.Dependents(it.ID), x.Former(it.ID)})
		}
		// It still waits, for something it does not name.
		w, _ := x.Get(open)
		if ids, prose := x.Blockers(w); !slices.Equal(ids, []string{"SHOP-2"}) || len(prose) != 1 || x.Ready(w) {
			t.Errorf("blocked by %v %v", ids, prose)
		}
	}
	p, err := v.Project("SHOP")
	if err != nil {
		t.Fatal(err)
	}
	x, err := p.Index()
	if err != nil {
		t.Fatal(err)
	}
	leaks("the project", x.Files)

	// Hidden and missing get one answer.
	same := func(what string, hidden, missing error, a, b string) {
		t.Helper()
		if hidden == nil || missing == nil || strings.ReplaceAll(hidden.Error(), a, "?") != strings.ReplaceAll(missing.Error(), b, "?") {
			t.Errorf("%s: %v, but %v", what, hidden, missing)
		}
	}
	on := func(id string) error { return v.On(id, func(*taskroll.Project, string) error { return nil }) }
	same("an item", on("API-2"), on("API-999"), "API-2", "API-999")
	same("an item that left", on(moved), on("SHOP-999"), moved, "SHOP-999")
	if err := on(back); err != nil {
		t.Errorf("one that came: %v", err)
	}
	project := func(key string) error { _, err := v.Project(key); return err }
	same("a project", project("API"), project("NOPE"), "API", "NOPE")
	index := func(key string) error { _, _, err := v.Index(key); return err }
	same("an index", index("API"), index("NOPE"), "API", "NOPE")
	same("a rename", v.Rename("API", "x"), v.Rename("NOPE", "x"), "API", "NOPE")
	move := func(key string) error {
		_, err := v.Move("eve", "SHOP-2", key, taskroll.Edit{Epic: key + "-1"})
		return err
	}
	same("a move", move("API"), move("NOPE"), "API", "NOPE")
	depend := func(id string) error {
		_, err := p.Edit("eve", "SHOP-2", taskroll.Edit{Depends: taskroll.ListEdit{Add: []string{id}}})
		return err
	}
	same("a reference", depend("API-2"), depend("NOPE-2"), "API-2", "NOPE-2")
	undepend := func(id string) error {
		_, err := p.Edit("eve", open, taskroll.Edit{Depends: taskroll.ListEdit{Remove: []string{id}}})
		return err
	}
	same("removing one", undepend("API-2 after review"), undepend("NOPE-2 after review"), "API-2", "NOPE-2")

	// A change by somebody who does not see all of an item keeps the rest.
	title := "still waits"
	for _, id := range []string{open, came} {
		got, err := p.Edit("eve", id, taskroll.Edit{Title: &title, Labels: taskroll.ListEdit{Add: []string{"x"}}})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := p.Store("eve").Comment(id, "hm"); err != nil {
			t.Fatal(err)
		}
		_ = got
	}
	if _, err := p.Edit("eve", open, taskroll.Edit{Depends: taskroll.ListEdit{Remove: []string{"SHOP-2"}}}); err != nil {
		t.Fatal(err)
	}
	if w, _ := item(t, all, open); w.Title != title || !slices.Equal(w.Depends, []string{"API-2 after review"}) || !slices.Equal(w.Closes, []string{"API-3"}) {
		t.Errorf("what was hidden is lost: %+v", w)
	}
	if c, _ := item(t, all, came); c.Comments[0].Body != "Moved from API-1 to SHOP-1; it was "+back+"." {
		t.Errorf("the note is lost: %+v", c.Comments)
	}
	if e, _ := item(t, all, "SHOP-1"); !strings.Contains(e.Comments[0].Body, "as API-") {
		t.Errorf("the epic's note is lost: %+v", e.Comments)
	}
	// And a move carries what is hidden along.
	if err := all.NewProject("OPS", "Operations"); err != nil {
		t.Fatal(err)
	}
	if _, err := mustProject(t, d, "OPS").CreateEpic("ana", taskroll.NewEpic{Title: "E"}); err != nil {
		t.Fatal(err)
	}
	w := d.For(1, func(_ int, key string) bool { return key != "API" })
	if _, err := w.Move("eve", open, "OPS", taskroll.Edit{Epic: "OPS-1"}); err != nil {
		t.Fatal(err)
	}
	if o, _ := item(t, all, open); o.ID != "OPS-2" || !slices.Equal(o.Depends, []string{"API-2 after review"}) || !slices.Equal(o.Closes, []string{"API-3"}) {
		t.Errorf("a move lost what was hidden: %+v", o)
	}
	none := d.For(1, func(int, string) bool { return false })
	if all, err := none.Projects(); err != nil || len(all) != 0 {
		t.Errorf("%v %v", all, err)
	}
	if x, _, err := none.Index(""); err != nil || len(x.Files) != 0 {
		t.Errorf("%v", err)
	}
}

func TestArchivedInProjects(t *testing.T) {
	t.Parallel()
	d, v := two(t)
	add(t, d, "SHOP", taskroll.NewTask{Title: "waits", Depends: []string{"API-2"}})
	p := mustProject(t, d, "API")
	for _, id := range []string{"API-2", "API-3"} {
		if _, err := p.Store("ana").SetStatus(id, "done", ""); err != nil {
			t.Fatal(err)
		}
	}
	if res, err := p.Archive("v1", time.Now()); err != nil || res.Epics != 1 {
		t.Fatalf("%+v %v", res, err)
	}
	if w, x := item(t, v, "SHOP-4"); !x.Ready(w) {
		t.Error("blocked by what is archived")
	}
	if err := v.On("API-2", func(*taskroll.Project, string) error { return nil }); err == nil || !strings.Contains(err.Error(), "archived") {
		t.Errorf("%v", err)
	}
	if id, err := p.CreateEpic("ana", taskroll.NewEpic{Title: "Next"}); err != nil || id != "API-4" {
		t.Errorf("%s %v", id, err)
	}
	again := created(t)
	if _, err := again.Import("API", export(t, d, "API"), "", anyone, nil); err != nil {
		t.Fatal(err)
	}
	if id, err := mustProject(t, again, "API").CreateEpic("ana", taskroll.NewEpic{Title: "x"}); err != nil || id != "API-5" {
		t.Errorf("after an export: %s %v", id, err)
	}
	if err := again.For(0, anyone).On("API-3", func(*taskroll.Project, string) error { return nil }); err == nil || !strings.Contains(err.Error(), "archived") {
		t.Errorf("after an export: %v", err)
	}
}

// A list and a comment stay quick with ten thousand items.
func TestTenThousandItems(t *testing.T) {
	if testing.Short() {
		t.Skip("slow")
	}
	if raceDetector { // which has no limit to keep; see below
		t.Parallel()
	}
	d, v := two(t)
	signIn(t, d, map[string]string{"a": "robin"})
	v.user = 1
	mustAssign(t, v, "SHOP-2", "me", "robin") // and so all the copies of it below
	p := mustProject(t, d, "SHOP")
	err := p.Records.Write(func(w *taskroll.Writing) (taskroll.Change, error) {
		f := w.Files[0]
		for i := range 10_000 {
			id, err := w.Next()
			if err != nil {
				return taskroll.Change{}, err
			}
			it := f.Items[0]
			it.ID, it.Description = id, strings.Repeat("words ", 60)
			if i > 0 {
				it.Depends = []string{fmt.Sprintf("SHOP-%d", i+3)}
			}
			f.Items = append(f.Items, it)
		}
		return taskroll.Change{Files: []*taskroll.File{f}}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	took := func(what string, fn func() error) {
		t.Helper()
		best := time.Hour
		for range 5 {
			at := time.Now()
			if err := fn(); err != nil {
				t.Fatal(err)
			}
			best = min(best, time.Since(at))
		}
		t.Logf("%s: %v", what, best)
		// Far off, whatever the machine is busy with, but not with the race
		// detector, which is many times slower: CI times it without.
		if best > 2*time.Second && !raceDetector {
			t.Errorf("%s took %v", what, best)
		}
	}
	took("a list", func() error { _, _, err := v.Index(""); return err })
	took("a comment", func() error {
		return v.On("SHOP-500", func(p *taskroll.Project, id string) error {
			_, err := p.Store("ana").Comment(id, "x")
			return err
		})
	})
	n := 0
	took("a move", func() error {
		n++ // to another place each time
		return v.On("SHOP-500", func(p *taskroll.Project, id string) error {
			return p.Reorder(id, taskroll.Place{After: fmt.Sprintf("SHOP-%d", 1000*n)})
		})
	})
	took("new ranks for all", func() error {
		return d.write(func(tx *sql.Tx) error { return itemsOf(d.fileOf(t, "SHOP-500")).spread(tx) })
	})
	took("an export", func() error { return d.Export("SHOP", filepath.Join(t.TempDir(), "x")) })
}

func TestNoProject(t *testing.T) {
	t.Parallel()
	var none *NoProjectError
	if _, err := created(t).For(0, anyone).Project("SHOP"); !errors.As(err, &none) {
		t.Errorf("%v", err)
	}
}
