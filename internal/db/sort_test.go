package db

import (
	"database/sql"
	"errors"
	"fmt"
	"math/rand/v2"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/hvish/taskroll"
	"github.com/hvish/taskroll/internal/order"
)

func (d *DB) fileOf(t *testing.T, id string) (file int64) {
	t.Helper()
	if err := d.sql.QueryRow(`SELECT file FROM item WHERE key = ?`, id).Scan(&file); err != nil {
		t.Fatal(err)
	}
	return file
}

func reorder(v *View, id string, to taskroll.Place) error {
	return v.On(id, func(p *taskroll.Project, id string) error { return p.Reorder(id, to) })
}

// tasksOf is what a list shows of an epic, and epicsIn a project's epics.
func tasksOf(t *testing.T, v *View, epic string) string {
	t.Helper()
	x, _, err := v.Index(taskroll.Prefix(epic))
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, it := range x.List(taskroll.Filter{All: true, Epics: []string{epic}}) {
		ids = append(ids, it.ID)
	}
	return strings.Join(ids, " ")
}

func epicsIn(t *testing.T, v *View, key string) string {
	t.Helper()
	x, _, err := v.Index(key)
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, e := range x.Epics() {
		ids = append(ids, e.ID)
	}
	return strings.Join(ids, " ")
}

// ranks is every rank by the row it is of.
func ranks(t *testing.T, d *DB) map[string]string {
	t.Helper()
	rows, err := d.sql.Query(`SELECT 'item ' || key, rank FROM item UNION ALL SELECT 'file ' || id, rank FROM file`)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	out := map[string]string{}
	for rows.Next() {
		var of, rank string
		if err := rows.Scan(&of, &rank); err != nil {
			t.Fatal(err)
		}
		if out[of] = rank; rank != "" && !order.Valid(rank) {
			t.Errorf("%s has the rank %q", of, rank)
		}
	}
	return out
}

func differ(a, b map[string]string) (n int) {
	for k := range a {
		if a[k] != b[k] {
			n++
		}
	}
	return n
}

// sorting has SHOP-1 with SHOP-2 to SHOP-6, and the epics SHOP-7 with SHOP-8,
// and SHOP-9.
func sorting(t *testing.T) (*DB, *View) {
	t.Helper()
	d, v := two(t)
	for i := range 3 {
		add(t, d, "SHOP", taskroll.NewTask{Title: fmt.Sprint(i)})
	}
	p := mustProject(t, d, "SHOP")
	for _, title := range []string{"Second", "Third"} {
		epic, err := p.CreateEpic("ana", taskroll.NewEpic{Title: title})
		if err != nil {
			t.Fatal(err)
		}
		if title == "Second" {
			if _, err := p.AddTask("ana", taskroll.NewTask{Epic: epic, Title: "in the second"}); err != nil {
				t.Fatal(err)
			}
		}
	}
	return d, v
}

func TestReorder(t *testing.T) {
	t.Parallel()
	d, v := sorting(t)
	records := dumpRecords(t, d)
	for _, c := range []struct {
		id   string
		to   taskroll.Place
		want string // of the epic, or the epics
		rows int
	}{
		{"SHOP-4", taskroll.Place{First: true}, "SHOP-4 SHOP-2 SHOP-3 SHOP-5 SHOP-6", 1},
		{"shop-2", taskroll.Place{Last: true}, "SHOP-4 SHOP-3 SHOP-5 SHOP-6 SHOP-2", 1},
		{"SHOP-2", taskroll.Place{Last: true}, "SHOP-4 SHOP-3 SHOP-5 SHOP-6 SHOP-2", 0},
		{"SHOP-6", taskroll.Place{Before: "shop-3"}, "SHOP-4 SHOP-6 SHOP-3 SHOP-5 SHOP-2", 1},
		{"SHOP-4", taskroll.Place{After: "SHOP-5"}, "SHOP-6 SHOP-3 SHOP-5 SHOP-4 SHOP-2", 1},
		{"SHOP-4", taskroll.Place{After: "SHOP-5"}, "SHOP-6 SHOP-3 SHOP-5 SHOP-4 SHOP-2", 0},
		{"SHOP-2", taskroll.Place{After: "SHOP-6", Before: "SHOP-3"}, "SHOP-6 SHOP-2 SHOP-3 SHOP-5 SHOP-4", 1},
		{"SHOP-3", taskroll.Place{After: "SHOP-6", Before: "SHOP-4"}, "SHOP-6 SHOP-2 SHOP-5 SHOP-3 SHOP-4", 1}, // others came between
		{"SHOP-2", taskroll.Place{After: "SHOP-6"}, "SHOP-6 SHOP-2 SHOP-5 SHOP-3 SHOP-4", 0},
		{"SHOP-9", taskroll.Place{First: true}, "SHOP-9 SHOP-1 SHOP-7", 1},
		{"SHOP-1", taskroll.Place{After: "SHOP-7"}, "SHOP-9 SHOP-7 SHOP-1", 1},
		{"SHOP-1", taskroll.Place{Before: "SHOP-7"}, "SHOP-9 SHOP-1 SHOP-7", 1},
	} {
		was := ranks(t, d)
		if err := reorder(v, c.id, c.to); err != nil {
			t.Fatalf("%s %+v: %v", c.id, c.to, err)
		}
		have := tasksOf(t, v, "SHOP-1")
		if len(strings.Fields(c.want)) == 3 {
			have = epicsIn(t, v, "SHOP")
		}
		if n := differ(was, ranks(t, d)); have != c.want || n != c.rows {
			t.Errorf("%s %+v: %s, with %d ranks changed", c.id, c.to, have, n)
		}
	}
	if dumpRecords(t, d) != records {
		t.Error("a record changed")
	}
	// Another status, as from a drag between the board's columns, is no move.
	was := ranks(t, d)
	for _, status := range []string{"in_progress", "todo"} {
		if err := v.On("SHOP-5", func(p *taskroll.Project, id string) error {
			_, err := p.Store("ana").SetStatus(id, status, "")
			return err
		}); err != nil {
			t.Fatal(err)
		}
	}
	if differ(was, ranks(t, d)) != 0 {
		t.Error("a status changed the order")
	}
	// The whole list: epic by epic, and what is ready alike.
	x, _, err := v.Index("SHOP")
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, it := range x.List(taskroll.Filter{Ready: true}) {
		ids = append(ids, it.ID)
	}
	if want := "SHOP-6 SHOP-2 SHOP-5 SHOP-3 SHOP-4 SHOP-8"; strings.Join(ids, " ") != want {
		t.Errorf("%v", ids)
	}
	sound(t, d)
}

func dumpRecords(t *testing.T, d *DB) (out string) {
	t.Helper()
	if err := d.sql.QueryRow(`SELECT group_concat(record, char(10)) FROM (SELECT record FROM item ORDER BY id)`).Scan(&out); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestReorderRefuses(t *testing.T) {
	t.Parallel()
	d, v := sorting(t)
	if err := v.NewProject("HID", "Hidden"); err != nil {
		t.Fatal(err)
	}
	if _, err := mustProject(t, d, "HID").CreateEpic("ana", taskroll.NewEpic{Title: "x"}); err != nil {
		t.Fatal(err)
	}
	del(t, v, "SHOP-3")
	if _, err := v.Move("ana", "SHOP-4", "SHOP", taskroll.Edit{Epic: "SHOP-7"}); err != nil {
		t.Fatal(err)
	}
	if _, err := v.Move("ana", "SHOP-5", "API", taskroll.Edit{Epic: "API-1"}); err != nil {
		t.Fatal(err)
	}
	seen := d.For("7", func(_, key string) bool { return key != "HID" })
	before, was := dump(t, d.sql), ranks(t, d)
	for _, c := range []struct {
		id   string
		to   taskroll.Place
		want string
	}{
		{"SHOP-2", taskroll.Place{Before: "SHOP-3"}, "SHOP-3 was deleted by ana"},
		{"SHOP-3", taskroll.Place{First: true}, "SHOP-3 was deleted by ana"},
		{"SHOP-2", taskroll.Place{Before: "SHOP-4"}, "SHOP-2 is sorted among the tasks of its epic SHOP-1; SHOP-4 is not one"},
		{"SHOP-2", taskroll.Place{After: "SHOP-5"}, "API-4 is not one"},
		{"SHOP-2", taskroll.Place{After: "SHOP-1"}, "SHOP-1 is not one"},
		{"SHOP-1", taskroll.Place{After: "SHOP-2"}, "SHOP-1 is an epic, which is sorted among the epics of its project; SHOP-2 is not one"},
		{"SHOP-1", taskroll.Place{After: "API-1"}, "API-1 is not one"},
		{"SHOP-1", taskroll.Place{After: "HID-1"}, "no item HID-1"},
		{"HID-1", taskroll.Place{First: true}, "no item HID-1"},
		{"SHOP-2", taskroll.Place{After: "SHOP-99"}, "no item SHOP-99"},
		{"SHOP-2", taskroll.Place{After: "SHOP-2"}, "beside itself"},
		{"SHOP-1", taskroll.Place{After: "SHOP-9", Before: "SHOP-7"}, "the order has changed"},
		{"SHOP-2", taskroll.Place{}, "name the place"},
		{"SHOP-2", taskroll.Place{First: true, Last: true}, "name the place"},
		{"SHOP-2", taskroll.Place{First: true, Before: "SHOP-6"}, "name the place"},
	} {
		if err := reorder(seen, c.id, c.to); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s %+v: %v", c.id, c.to, err)
		}
	}
	if dump(t, d.sql) != before || differ(was, ranks(t, d)) != 0 {
		t.Error("a refusal changed something")
	}

	// An archived epic is no neighbour, and entries are in no epic.
	_, p, ids := imported(t)
	debt, epic := "", ""
	for old, id := range ids {
		if strings.HasPrefix(old, "TD-") {
			debt = id
		} else if strings.HasPrefix(old, "epic-0") {
			epic = id
		}
	}
	if err := p.Reorder(debt, taskroll.Place{First: true}); err == nil || !strings.Contains(err.Error(), "belongs to no epic") {
		t.Errorf("%s: %v", debt, err)
	}
	if err := p.Reorder(epic, taskroll.Place{After: debt}); err == nil || !strings.Contains(err.Error(), debt+" is not one") {
		t.Errorf("%s: %v", debt, err)
	}
}

func TestReorderArchived(t *testing.T) {
	t.Parallel()
	d, v := sorting(t)
	p := mustProject(t, d, "SHOP")
	if _, err := p.Store("ana").SetStatus("SHOP-8", "done", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Archive("v1", time.Now()); err != nil {
		t.Fatal(err)
	}
	var archived *taskroll.ArchivedError
	if err := reorder(v, "SHOP-7", taskroll.Place{First: true}); !errors.As(err, &archived) {
		t.Errorf("%v", err)
	}
	if err := reorder(v, "SHOP-1", taskroll.Place{After: "SHOP-7"}); !errors.As(err, &archived) {
		t.Errorf("%v", err)
	}
}

// What is new, or comes from elsewhere, goes last; what comes back from the
// trash is between the neighbours it had.
func TestPlacesOfOthers(t *testing.T) {
	t.Parallel()
	d, v := sorting(t)
	del(t, v, "SHOP-6") // the last keeps its place before what comes after
	del(t, v, "SHOP-3")
	fresh := add(t, d, "SHOP", taskroll.NewTask{Title: "new"}) // SHOP-10
	if _, err := v.Move("ana", "SHOP-8", "SHOP", taskroll.Edit{Epic: "SHOP-1"}); err != nil {
		t.Fatal(err)
	}
	from, err := v.Move("ana", "API-2", "SHOP", taskroll.Edit{Epic: "SHOP-1"})
	if err != nil {
		t.Fatal(err)
	}
	if have, want := tasksOf(t, v, "SHOP-1"), "SHOP-2 SHOP-4 SHOP-5 "+fresh+" SHOP-8 "+from.ID; have != want {
		t.Errorf("%s, not %s", have, want)
	}
	// Neighbours of what is in the trash get other ranks, with it.
	for range 3 {
		if err := reorder(v, "SHOP-4", taskroll.Place{First: true}); err != nil {
			t.Fatal(err)
		}
		if err := reorder(v, "SHOP-4", taskroll.Place{After: "SHOP-2"}); err != nil {
			t.Fatal(err)
		}
	}
	if err := d.write(func(tx *sql.Tx) error { return itemsOf(d.fileOf(t, "SHOP-2")).spread(tx) }); err != nil {
		t.Fatal(err)
	}
	restore(t, v, "SHOP-3")
	restore(t, v, "SHOP-6")
	if have, want := tasksOf(t, v, "SHOP-1"), "SHOP-2 SHOP-4 SHOP-3 SHOP-5 SHOP-6 "+fresh+" SHOP-8 "+from.ID; have != want {
		t.Errorf("%s, not %s", have, want)
	}

	if err := reorder(v, "SHOP-9", taskroll.Place{Before: "SHOP-7"}); err != nil {
		t.Fatal(err)
	}
	del(t, v, "SHOP-9")
	epic, err := mustProject(t, d, "SHOP").CreateEpic("ana", taskroll.NewEpic{Title: "Fourth"})
	if err != nil {
		t.Fatal(err)
	}
	if have := epicsIn(t, v, "SHOP"); have != "SHOP-1 SHOP-7 "+epic {
		t.Error(have)
	}
	restore(t, v, "SHOP-9")
	if have := epicsIn(t, v, "SHOP"); have != "SHOP-1 SHOP-9 SHOP-7 "+epic {
		t.Error(have)
	}
	sound(t, d)
}

// Ten thousand times an item is put right after the same one, and as often
// right before it.
func TestReorderAtOneSpot(t *testing.T) {
	t.Parallel()
	d, v := two(t)
	for i := range 40 {
		add(t, d, "SHOP", taskroll.NewTask{Title: fmt.Sprint(i)})
	}
	del(t, v, "SHOP-20") // which keeps its place as well
	list := strings.Fields(tasksOf(t, v, "SHOP-1"))
	rows := map[string]int64{}
	for _, id := range list {
		var row int64
		if err := d.sql.QueryRow(`SELECT id FROM item WHERE key = ?`, id).Scan(&row); err != nil {
			t.Fatal(err)
		}
		rows[id] = row
	}
	l, longest, spread := itemsOf(d.fileOf(t, "SHOP-2")), 0, 0
	for name, place := range map[string]func(spot string) (taskroll.Place, int64, int64){
		"after":  func(spot string) (taskroll.Place, int64, int64) { return taskroll.Place{After: spot}, rows[spot], 0 },
		"before": func(spot string) (taskroll.Place, int64, int64) { return taskroll.Place{Before: spot}, 0, rows[spot] },
	} {
		spot := list[7]
		err := d.write(func(tx *sql.Tx) error { // in one, because each waits for the disk
			for range 10_000 {
				id := list[0] // the one that is there the longest
				if name == "after" {
					id = list[len(list)-1]
				}
				to, after, before := place(spot)
				if err := l.move(tx, rows[id], to, after, before); err != nil {
					return err
				}
				list = slices.DeleteFunc(list, func(x string) bool { return x == id })
				i := slices.Index(list, spot)
				if after != 0 {
					i++
				}
				list = slices.Insert(list, i, id)
				var length int
				if err := tx.QueryRow(`SELECT length(rank) FROM item WHERE id = ?`, rows[id]).Scan(&length); err != nil {
					return err
				}
				if longest = max(longest, length); length <= 10 {
					spread++
				}
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		if have := tasksOf(t, v, "SHOP-1"); have != strings.Join(list, " ") {
			t.Errorf("%s: %s, not %s", name, have, strings.Join(list, " "))
		}
	}
	t.Logf("the longest rank has %d digits; new ones about %d times", longest, spread)
	if longest > order.Max || longest < 20 {
		t.Errorf("the longest rank has %d digits", longest)
	}
	ranks(t, d)
	sound(t, d)
}

// Several people sort, add, delete and move at once: nothing is lost, and
// no two have one rank, which the database would refuse.
func TestReorderAmongOtherWrites(t *testing.T) {
	t.Parallel()
	d, v := sorting(t)
	for i := range 6 {
		add(t, d, "SHOP", taskroll.NewTask{Title: fmt.Sprint(i)})
	}
	want := strings.Fields(tasksOf(t, v, "SHOP-1"))
	var wg sync.WaitGroup
	for w := range 4 {
		wg.Go(func() {
			r := rand.New(rand.NewPCG(uint64(w), 1))
			for range 25 {
				a, b := want[r.IntN(len(want))], want[r.IntN(len(want))]
				to := []taskroll.Place{{Before: b}, {After: b}, {First: true}, {Last: true}}[r.IntN(4)]
				if a == b && to.Before+to.After != "" {
					continue
				}
				if err := reorder(v, a, to); err != nil {
					var gone *taskroll.DeletedError
					if !errors.As(err, &gone) && !strings.Contains(err.Error(), "is not one of them") {
						t.Errorf("%s %+v: %v", a, to, err)
					}
				}
			}
		})
	}
	wg.Go(func() {
		for range 10 {
			if _, err := v.Delete("ana", "SHOP-3", agree); err != nil {
				t.Error(err)
			}
			if _, err := v.Restore("SHOP-3"); err != nil {
				t.Error(err)
			}
		}
	})
	wg.Go(func() {
		for range 5 {
			for _, epic := range []string{"SHOP-7", "SHOP-1"} {
				if _, err := v.Move("ana", "SHOP-4", "SHOP", taskroll.Edit{Epic: epic}); err != nil {
					t.Error(err)
				}
			}
		}
	})
	wg.Wait()
	have := strings.Fields(tasksOf(t, v, "SHOP-1"))
	slices.Sort(have)
	slices.Sort(want)
	if !slices.Equal(have, want) {
		t.Errorf("%v, not %v", have, want)
	}
	ranks(t, d)
	sound(t, d)
}

// The order goes out with an export and comes back with an import. An export
// of a project nobody sorted says nothing of it, as before.
func TestExportKeepsTheOrder(t *testing.T) {
	t.Parallel()
	d, v := sorting(t)
	for name, text := range tree(t, export(t, d, "SHOP")) {
		if strings.Contains(text, `"order"`) {
			t.Errorf("%s: %s", name, text)
		}
	}
	for id, to := range map[string]taskroll.Place{"SHOP-9": {First: true}, "SHOP-6": {Before: "SHOP-3"}} {
		if err := reorder(v, id, to); err != nil {
			t.Fatal(err)
		}
	}
	dir := export(t, d, "SHOP")
	p, err := taskroll.OpenProject(dir)
	if err != nil {
		t.Fatal(err)
	}
	x, err := p.Index()
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, f := range x.Files {
		for _, it := range f.Records() {
			ids = append(ids, it.ID)
		}
	}
	if have := strings.Join(ids, " "); have != "SHOP-9 SHOP-1 SHOP-2 SHOP-6 SHOP-3 SHOP-4 SHOP-5 SHOP-7 SHOP-8" {
		t.Errorf("in a repository: %s", have)
	}
	back := created(t)
	if _, err := back.Import("SHOP", dir, "", anyone, nil); err != nil {
		t.Fatal(err)
	}
	bv := back.For("7", anyone)
	if epicsIn(t, bv, "SHOP") != "SHOP-9 SHOP-1 SHOP-7" || tasksOf(t, bv, "SHOP-1") != "SHOP-2 SHOP-6 SHOP-3 SHOP-4 SHOP-5" {
		t.Errorf("%s; %s", epicsIn(t, bv, "SHOP"), tasksOf(t, bv, "SHOP-1"))
	}
	if strings.Contains(dumpRecords(t, back), `"order"`) {
		t.Error("the database has the order twice")
	}
	if again := export(t, back, "SHOP"); !strings.Contains(tree(t, again)["data/SHOP-9.jsonl"], `"order"`) {
		t.Error("the order is not in an export of the copy")
	}
}

// A database from before the sorting has the order it had: items by their
// lines, epics by number, and what is in its trash in between.
func TestMigrationKeepsTheOrder(t *testing.T) {
	t.Parallel()
	d, err := Open(oldCopy(t, "v2"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	v := d.For("7", anyone)
	if have := epicsIn(t, v, "OPS"); have != "OPS-1 OPS-4 OPS-6 OPS-7 OPS-8 OPS-9 OPS-10 OPS-11 OPS-12 OPS-13 OPS-14" {
		t.Error(have)
	}
	p, err := taskroll.OpenProject(filepath.Join("testdata", "v2", "SHOP"))
	if err != nil {
		t.Fatal(err)
	}
	x, err := p.Index()
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range x.Files {
		var want []string
		for _, it := range f.Items {
			want = append(want, it.ID)
		}
		if f.IsEpic() && tasksOf(t, v, f.Epic.ID) != strings.Join(want, " ") {
			t.Errorf("%s: %s, not %v", f.Epic.ID, tasksOf(t, v, f.Epic.ID), want)
		}
	}
	gone, err := v.Trash("SHOP")
	if err != nil || len(gone) != 3 {
		t.Fatalf("%+v %v", gone, err)
	}
	for _, g := range gone {
		restore(t, v, g.ID)
	}
	if have := epicsIn(t, v, "SHOP"); have != "SHOP-1 SHOP-10 SHOP-17 SHOP-23 SHOP-32 SHOP-36" {
		t.Error(have)
	}
	if have := tasksOf(t, v, "SHOP-1"); have != "SHOP-2 SHOP-3 SHOP-4 SHOP-5 SHOP-6 SHOP-7 SHOP-8 SHOP-9 SHOP-30" {
		t.Error(have)
	}
}
