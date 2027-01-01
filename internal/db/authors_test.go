package db

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/hvish/taskroll"
)

// signed is who signed what of an item, by label and number.
func signed(it taskroll.Item) string {
	var out []string
	eachAuthor(&it, func(p *taskroll.Person) { out = append(out, p.Name+p.Handle()) })
	return strings.Join(out, " ")
}

func comment(t *testing.T, v *View, actor, id, body string) {
	t.Helper()
	if err := v.On(id, func(p *taskroll.Project, id string) error {
		_, err := p.Store(actor).Comment(id, body)
		return err
	}); err != nil {
		t.Fatal(err)
	}
}

func finish(t *testing.T, v *View, actor, id, status string) {
	t.Helper()
	if err := v.On(id, func(p *taskroll.Project, id string) error {
		_, err := p.Store(actor).SetStatus(id, status, "")
		return err
	}); err != nil {
		t.Fatal(err)
	}
}

func TestAuthors(t *testing.T) {
	t.Parallel()
	d, _ := two(t)
	may := signIn(t, d, map[string]string{"sub-a": "robin", "sub-b": "kim"})
	robin, kim, nobody := d.For(1, may), d.For(2, may), d.For(0, may)
	before, _ := item(t, robin, "SHOP-2")
	comment(t, nobody, "old robin", "SHOP-2", "from before")
	comment(t, robin, "robin", "SHOP-2", "one")
	comment(t, kim, "kim", "SHOP-2", "two")
	comment(t, nobody, "old robin", "SHOP-2", "last")
	finish(t, kim, "kim", "SHOP-2", taskroll.StatusDone)
	start := signed(before)
	created, _, _ := strings.Cut(start, " ")
	want := created + " kim#2 old robin robin#1 kim#2 old robin"
	if it, _ := item(t, robin, "SHOP-2"); signed(it) != want {
		t.Errorf("signed %q, not %q", signed(it), want)
	}
	// A new name is there at once, on all of it, for everybody who reads.
	if _, err := d.Rename(2, "Kim Berg"); err != nil {
		t.Fatal(err)
	}
	want = strings.ReplaceAll(want, "kim#2", "Kim Berg#2")
	if it, _ := item(t, robin, "SHOP-2"); signed(it) != want {
		t.Errorf("signed %q, not %q", signed(it), want)
	}
	// Nor is the name anywhere in the records.
	var n int
	if err := d.sql.QueryRow(`SELECT count(*) FROM item WHERE record LIKE '%"kim"%' OR record LIKE '%Kim Berg%'`).Scan(&n); err != nil || n != 0 {
		t.Errorf("%d records have the name (%v)", n, err)
	}
	// It goes along to another project, where the move is signed as well.
	epic := "API-1"
	moved, err := kim.Move("Kim Berg", "SHOP-2", "API", taskroll.Edit{Epic: epic})
	if err != nil {
		t.Fatal(err)
	}
	want += " Kim Berg#2"
	if it, _ := item(t, robin, moved.ID); signed(it) != want {
		t.Errorf("moved, signed %q, not %q", signed(it), want)
	}
	// Reopened, nobody closed it.
	finish(t, robin, "robin", moved.ID, taskroll.StatusTodo)
	if it, _ := item(t, robin, moved.ID); it.ClosedBy != (taskroll.Person{}) || len(it.Comments) != 5 {
		t.Errorf("closed by %+v", it.ClosedBy)
	}
	// A user who is not there signs nothing.
	if err := d.For(9, may).On(moved.ID, func(p *taskroll.Project, id string) error {
		_, err := p.Store("eve").Comment(id, "x")
		return err
	}); err == nil || !strings.Contains(err.Error(), "not known here") {
		t.Errorf("a user who is not there: %v", err)
	}

	// The trash says who, by the name of now.
	if _, err := kim.Delete("Kim Berg", moved.ID, func(taskroll.Item, int) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Rename(2, "K. Berg"); err != nil {
		t.Fatal(err)
	}
	if all, err := robin.Trash(""); err != nil || len(all) != 1 || all[0].By != "K. Berg" {
		t.Errorf("%+v %v", all, err)
	}
	if err := robin.On(moved.ID, nil); err == nil || !strings.Contains(err.Error(), "K. Berg") {
		t.Errorf("%v", err)
	}
	if _, err := robin.Restore(moved.ID); err != nil {
		t.Fatal(err)
	}
}

func TestCredit(t *testing.T) {
	t.Parallel()
	d, _ := two(t)
	may := signIn(t, d, map[string]string{"sub-a": "robin", "sub-b": "kim"})
	old, kim := d.For(0, may), d.For(2, may)
	comment(t, old, "robin (laptop)", "SHOP-2", "a")
	comment(t, kim, "kim", "SHOP-2", "b")
	comment(t, old, "operator", "SHOP-2", "c")
	comment(t, old, "robin (laptop)", "SHOP-3", "d")
	if _, err := old.Delete("robin (laptop)", "SHOP-3", func(taskroll.Item, int) error { return nil }); err != nil {
		t.Fatal(err)
	}
	was, _ := item(t, kim, "SHOP-2")
	times := func(name string) int {
		t.Helper()
		all, err := d.Unknown()
		if err != nil {
			t.Fatal(err)
		}
		if i := slices.IndexFunc(all, func(s Signed) bool { return s.Name == name }); i >= 0 {
			return all[i].Times
		}
		return 0
	}
	if times("robin (laptop)") != 3 || times("operator") != 1 || times("kim") != 0 {
		t.Error("the names are not counted right")
	}
	// All or nothing: one of the names is not in use.
	if _, _, err := d.Credit(1, []string{"operator", "Robin (laptop)"}); err == nil || times("operator") != 1 {
		t.Errorf("a name nobody used: %v", err)
	}
	if _, _, err := d.Credit(9, []string{"operator"}); err == nil {
		t.Error("credited to nobody")
	}
	if u, n, err := d.Credit(1, []string{"operator", "robin (laptop)", "operator"}); err != nil || n != 4 || u.Name != "robin" {
		t.Errorf("%+v %d %v", u, n, err)
	}
	if times("robin (laptop)")+times("operator") != 0 {
		t.Error("something is left")
	}
	it, _ := item(t, kim, "SHOP-2")
	if !strings.HasSuffix(signed(it), "robin#1 kim#2 robin#1") {
		t.Errorf("signed %q", signed(it))
	}
	// Nothing but who signed it is changed.
	eachAuthor(&it, func(p *taskroll.Person) { *p = taskroll.Person{} })
	eachAuthor(&was, func(p *taskroll.Person) { *p = taskroll.Person{} })
	a, _ := json.Marshal(it)
	b, _ := json.Marshal(was)
	if string(a) != string(b) {
		t.Errorf("it was\n%s\nand is\n%s", b, a)
	}
	if all, err := kim.Trash(""); err != nil || len(all) != 1 || all[0].By != "robin" {
		t.Errorf("%+v %v", all, err)
	}
	if back, err := kim.Restore("SHOP-3"); err != nil {
		t.Error(back, err)
	}
	if it, _ := item(t, kim, "SHOP-3"); !strings.HasSuffix(signed(it), "robin#1") {
		t.Errorf("signed %q", signed(it))
	}
}

// An export says who by name alone, and an import finds the user of the name.
func TestAuthorsInAnExport(t *testing.T) {
	t.Parallel()
	d, _ := two(t)
	may := signIn(t, d, map[string]string{"sub-a": "robin", "sub-b": "kim"})
	comment(t, d.For(1, may), "robin", "SHOP-2", "mine")
	comment(t, d.For(0, may), "ana b", "SHOP-2", "not a user's")
	dir := filepath.Join(t.TempDir(), "x")
	if err := d.Export("SHOP", dir); err != nil {
		t.Fatal(err)
	}
	files, err := filepath.Glob(filepath.Join(taskroll.DataDir(dir), "*.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	var all string
	for _, f := range files {
		raw, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		all += string(raw)
	}
	if !strings.Contains(all, `"author":"robin","body":"mine"`) || !strings.Contains(all, `"author":"ana b"`) {
		t.Errorf("the export has\n%s", all)
	}
	there, err := Create(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = there.Close() }()
	may = signIn(t, there, map[string]string{"x": "kim", "y": "robin"})
	if _, err := there.Import("SHOP", dir, "", may, nil); err != nil {
		t.Fatal(err)
	}
	if it, _ := item(t, there.For(1, may), "SHOP-2"); !strings.HasSuffix(signed(it), "robin#2 ana b") {
		t.Errorf("signed %q", signed(it))
	}
}

// Whatever rewrites a record leaves who signed it where it was.
func TestAuthorsStay(t *testing.T) {
	t.Parallel()
	d, _ := two(t)
	may := signIn(t, d, map[string]string{"sub-a": "robin", "sub-b": "kim"})
	robin, kim := d.For(1, may), d.For(2, may)
	p, err := robin.Project("SHOP")
	if err != nil {
		t.Fatal(err)
	}
	it, err := p.AddTask("robin", taskroll.NewTask{Epic: "SHOP-1", Title: "mine", Depends: []string{"API-2", "API-3"}})
	if err != nil {
		t.Fatal(err)
	}
	comment(t, d.For(0, may), "somebody", it.ID, "a")
	comment(t, robin, "robin", it.ID, "b")
	want := "robin#1  somebody robin#1"
	check := func(after string) {
		t.Helper()
		if got, _ := item(t, robin, it.ID); signed(got) != want {
			t.Errorf("after %s it is signed %q, not %q", after, signed(got), want)
		}
	}
	check("adding it")
	// A reference follows the task it names.
	if _, err := kim.Move("kim", "API-2", "SHOP", taskroll.Edit{Epic: "SHOP-1"}); err != nil {
		t.Fatal(err)
	}
	check("a move of what it depends on")
	// Somebody who does not see all of it changes it, and sees who signed it.
	half := d.For(2, func(_ int, key string) bool { return key != "API" })
	comment(t, half, "kim", it.ID, "c")
	want += " kim#2"
	check("a comment by one who does not see API")
	if got, _ := item(t, half, it.ID); signed(got) != want {
		t.Errorf("one who does not see API reads %q", signed(got))
	}
	if _, err := d.Board(1, may).DeleteProject("API", "API"); err != nil {
		t.Fatal(err)
	}
	check("deleting a project it names")
	if err := p.Reorder(it.ID, taskroll.Place{First: true}); err != nil {
		t.Fatal(err)
	}
	check("sorting it")
}

// An import gives a signature to the one user who has the name and may use the
// project, says so, and leaves every other name as it is.
func TestAuthorsOfAnImport(t *testing.T) {
	t.Parallel()
	from, _ := two(t)
	for _, name := range []string{"robin", "robin", "off", "twice", "account 1", "hidden"} {
		comment(t, from.For(0, anyone), name, "SHOP-2", "x")
	}
	dir := filepath.Join(t.TempDir(), "x")
	if err := from.Export("SHOP", dir); err != nil {
		t.Fatal(err)
	}
	d := created(t)
	signIn(t, d, map[string]string{"a": "", "b": "robin", "c": "off", "d": "twice", "e": "twice", "f": "hidden"})
	if _, err := d.SetActive(3, false); err != nil {
		t.Fatal(err)
	}
	res, err := d.Import("SHOP", dir, "", func(user int, _ string) bool { return user != 6 }, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(res.Signed, []Signed{{"robin", 2}}) {
		t.Errorf("it says %+v", res.Signed)
	}
	if it, _ := item(t, d.For(2, anyone), "SHOP-2"); !strings.HasSuffix(signed(it), " robin#2 robin#2 off twice account 1 hidden") {
		t.Errorf("signed %q", signed(it))
	}
}

func TestCreditArchived(t *testing.T) {
	t.Parallel()
	d, _ := two(t)
	signIn(t, d, map[string]string{"a": "robin"})
	comment(t, d.For(0, anyone), "old", "SHOP-2", "x")
	if _, err := d.sql.Exec(`UPDATE item SET file = NULL, open = 0 WHERE key = 'SHOP-2'`); err != nil {
		t.Fatal(err)
	}
	if _, n, err := d.Credit(1, []string{"old"}); err != nil || n != 1 {
		t.Errorf("%d %v", n, err)
	}
}

// A column that does not fit its record is said, not guessed at.
func TestAuthorsThatDoNotFit(t *testing.T) {
	t.Parallel()
	d, v := two(t)
	signIn(t, d, map[string]string{"a": "robin"})
	item(t, v, "SHOP-2") // and so it is in the cache
	if _, err := d.sql.Exec(`UPDATE item SET authors = '{"comments":[1]}' WHERE key = 'SHOP-2'`); err != nil {
		t.Fatal(err)
	}
	if _, _, err := v.Index("SHOP"); err == nil || !strings.Contains(err.Error(), "fewer comments") {
		t.Errorf("%v", err)
	}
}

// A build that is still running when a newer one changes the database stops
// using it.
func TestChangedByANewerBuild(t *testing.T) {
	t.Parallel()
	d, v := two(t)
	if _, err := d.sql.Exec(`PRAGMA user_version = 99`); err != nil {
		t.Fatal(err)
	}
	if err := d.Check(); err == nil || !strings.Contains(err.Error(), "newer taskroll") {
		t.Errorf("a read: %v", err)
	}
	if err := v.NewProject("NEW", "x"); err == nil || !strings.Contains(err.Error(), "newer taskroll") {
		t.Errorf("a write: %v", err)
	}
}
