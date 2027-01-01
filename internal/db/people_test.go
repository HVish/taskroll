package db

import (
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

const idp = "https://id.example.com"

func login(subject string) Identity { return Identity{idp, subject} }

// signIn adds users by what the provider calls them, in the order of that, and
// has them sign in with a name. It returns the rule that they may use every
// project.
func signIn(t *testing.T, d *DB, names map[string]string) Access {
	t.Helper()
	accounts := make([]string, 0, len(names))
	for a := range names {
		accounts = append(accounts, a)
	}
	slices.Sort(accounts)
	for _, a := range accounts {
		if _, err := d.AddUser(login(a), ""); err != nil {
			t.Fatal(err)
		}
		if _, err := d.SignedIn(login(a), names[a]); err != nil {
			t.Fatal(err)
		}
	}
	return anyone
}

func assign(v *View, id, who string) error {
	return v.On(id, func(p *taskroll.Project, id string) error {
		_, err := p.Edit("ana", id, taskroll.Edit{Assignee: &who})
		return err
	})
}

func mustAssign(t *testing.T, v *View, id, who, want string) {
	t.Helper()
	if err := assign(v, id, who); err != nil {
		t.Fatalf("%s to %s: %v", id, who, err)
	}
	if it, _ := item(t, v, id); it.Assignee.Label() != want {
		t.Errorf("%s to %s: it is %+v, not %s", id, who, it.Assignee, want)
	}
}

func labels(people []taskroll.Person) string {
	var out []string
	for _, p := range people {
		out = append(out, p.Label())
	}
	return strings.Join(out, " ")
}

func TestAssign(t *testing.T) {
	t.Parallel()
	d, _ := two(t)
	names := map[string]string{"sub-a": "robin", "sub-b": "Sam Lee", "sub-c": "robin", "sub-d": "kim"}
	may := signIn(t, d, names)
	v := d.For(2, may)
	if it, _ := item(t, v, "SHOP-2"); it.Assignee != (taskroll.Person{}) {
		t.Errorf("a new task is for %+v", it.Assignee)
	}
	mustAssign(t, v, "SHOP-2", "me", "Sam Lee")
	mustAssign(t, v, "SHOP-2", "KIM", "kim")
	mustAssign(t, v, "SHOP-2", "robin#3", "robin#3")
	mustAssign(t, v, "SHOP-2", "#1", "robin#1")
	for who, why := range map[string]string{
		"robin":  "choose one of robin#1, robin#3",
		"nobody": "choose one of kim, robin#1, robin#3, Sam Lee, or me, or none",
		"#9":     "#9 cannot be assigned",
		"sub-d":  "nobody who can be assigned here",
		"#":      "nobody who",
	} {
		if err := assign(v, "SHOP-2", who); err == nil || !strings.Contains(err.Error(), why) || strings.Contains(strings.ReplaceAll(err.Error(), `"sub-d"`, ""), "sub-") {
			t.Errorf("%s: %v", who, err)
		}
	}
	if it, _ := item(t, v, "SHOP-2"); it.Assignee.ID != 1 {
		t.Errorf("a refusal changed it: %+v", it.Assignee)
	}
	for _, who := range []string{"kim", "none"} {
		if err := assign(v, "SHOP-1", who); err == nil || !strings.Contains(err.Error(), "has no assignee") {
			t.Errorf("an epic, to %s: %v", who, err)
		}
	}
	// A new name reaches the task, and a name is no longer shared.
	if _, err := d.Rename(1, "alex"); err != nil {
		t.Fatal(err)
	}
	if it, _ := item(t, v, "SHOP-2"); it.Assignee != (taskroll.Person{ID: 1, Name: "alex"}) {
		t.Errorf("%+v", it.Assignee)
	}
	mustAssign(t, v, "SHOP-2", "robin", "robin")
	mustAssign(t, v, "SHOP-2", "none", "")

	// Stopped: the task keeps the name, and gets no other change.
	mustAssign(t, v, "SHOP-2", "alex", "alex")
	if _, err := d.SetActive(1, false); err != nil {
		t.Fatal(err)
	}
	it, x := item(t, v, "SHOP-2")
	if it.Assignee != (taskroll.Person{ID: 1, Name: "alex", Gone: true}) {
		t.Errorf("%+v", it.Assignee)
	}
	if people, me, err := v.People("SHOP"); err != nil || labels(people) != "kim robin Sam Lee" || me != 2 {
		t.Errorf("%+v %d %v", people, me, err)
	}
	for _, who := range []string{"alex", "#1"} {
		if err := assign(v, "SHOP-3", who); err == nil {
			t.Errorf("%s can still be chosen", who)
		}
	}
	title := "renamed"
	if err := v.On("SHOP-2", func(p *taskroll.Project, id string) error {
		_, err := p.Edit("ana", id, taskroll.Edit{Title: &title})
		return err
	}); err != nil {
		t.Error(err)
	}
	people, me, _ := v.People("")
	for choice, want := range map[string]int{"alex": 1, "none": 1, "me": 0, "#1": 1} {
		f, err := x.PickAssignees([]string{choice}, people, me)
		if err != nil {
			t.Fatal(err)
		}
		n := 0
		for _, it := range x.List(taskroll.Filter{Assignees: f}) {
			if it.ID == "SHOP-2" || it.ID == "SHOP-3" {
				n++
			}
		}
		if n != want {
			t.Errorf("%s: %d items, not %d", choice, n, want)
		}
	}
	if _, me, _ := d.For(26, anyone).People("SHOP"); me != 0 {
		t.Error("one who does not exist is somebody")
	}
	if err := assign(d.For(26, anyone), "SHOP-3", "me"); err == nil || !strings.Contains(err.Error(), "sign in on the board") {
		t.Error(err)
	}
	if strings.Contains(dumpRecords(t, d), "alex") {
		t.Error("a record has the name")
	}
	sound(t, d)
}

// The provider's name is where one's own begins, and never replaces it.
func TestNamesAreTheirOwn(t *testing.T) {
	t.Parallel()
	d := created(t)
	if u, err := d.SignedIn(login("a"), "robin"); !errors.Is(err, ErrNoUser) {
		t.Errorf("a stranger: %+v %v", u, err)
	}
	if u, err := d.AddUser(login("a"), ""); err != nil || u.ID != 1 || u.Name != "account 1" || !u.Active {
		t.Fatalf("%+v %v", u, err)
	}
	for _, c := range [][2]string{{"", "account 1"}, {"robin", "robin"}, {"Robin Hood", "robin"}, {"", "robin"}} {
		if u, err := d.SignedIn(login("a"), c[0]); err != nil || u.Name != c[1] {
			t.Errorf("%q: %+v %v", c[0], u, err)
		}
	}
	if u, err := d.Rename(1, "alex"); err != nil || u.Name != "alex" {
		t.Errorf("%+v %v", u, err)
	}
	for _, bad := range []string{"", "a@example.com", "account 2", "me", "robin#3", "a\x00b", "a\u200bb"} {
		if _, err := d.Rename(1, bad); err == nil {
			t.Errorf("%q is a name", bad)
		}
	}
	if u, err := d.SignedIn(login("a"), "robin"); err != nil || u.Name != "alex" {
		t.Errorf("%+v %v", u, err)
	}
	if _, err := d.Rename(9, "x"); !errors.Is(err, ErrNoUser) {
		t.Error(err)
	}
}

// The same id at two providers is two people, until somebody says otherwise.
func TestLogins(t *testing.T) {
	t.Parallel()
	d := created(t)
	other := Identity{"https://sso.example.com", "a"}
	if _, err := d.AddUser(login("a"), "robin"); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Owner(other); !errors.Is(err, ErrNoUser) {
		t.Errorf("the other provider's a is somebody: %v", err)
	}
	if u, err := d.Link(1, other); err != nil || len(u.Identities) != 2 {
		t.Fatalf("%+v %v", u, err)
	}
	if u, err := d.SignedIn(other, "else"); err != nil || u.ID != 1 || u.Name != "robin" {
		t.Errorf("%+v %v", u, err)
	}
	// A login that is somebody's is not given to another.
	if _, err := d.AddUser(other, "kim"); err == nil || !strings.Contains(err.Error(), "user 1, robin") {
		t.Error(err)
	}
	if _, err := d.AddUser(login("b"), "kim"); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Link(2, other); err == nil {
		t.Error("a login was taken over")
	}
	if _, err := d.AddUser(Identity{"", "x"}, ""); err == nil {
		t.Error("a login of no provider")
	}
	if u, err := d.Unlink(login("a")); err != nil || u.ID != 1 || len(u.Identities) != 1 {
		t.Errorf("%+v %v", u, err)
	}
	if _, err := d.Owner(login("a")); !errors.Is(err, ErrNoUser) {
		t.Error(err)
	}
	if u, err := d.SetActive(1, false); err != nil || u.Active {
		t.Errorf("%+v %v", u, err)
	}
	if u, err := d.SignedIn(other, ""); err != nil || u.Active {
		t.Errorf("%+v %v", u, err)
	}
	if _, err := d.Unlink(other); err != nil {
		t.Fatal(err)
	}
	if _, err := d.SetActive(1, true); err == nil {
		t.Error("one without a login was let in")
	}
	if all, err := d.Users(); err != nil || len(all) != 2 || all[0].Active || !all[1].Active {
		t.Errorf("%+v %v", all, err)
	}
	// A refusal leaves nothing behind.
	if u, err := d.AddUser(login("c"), "me"); err == nil {
		t.Errorf("%+v", u)
	}
	if all, _ := d.Users(); len(all) != 2 {
		t.Errorf("%+v", all)
	}
}

// Version 4 knew people by what one provider, which it did not name, called
// them. They keep their number, name and tasks, and nobody gets in unasked.
func TestPeopleOfVersion4(t *testing.T) {
	t.Parallel()
	dir := oldCopy(t, "v3")
	old := rawOpen(t, dir)
	if _, err := old.Exec(migrations[3] + `
		INSERT INTO person (id, account, name) VALUES (1, '3', 'robin'), (4, '9', 'kim');
		INSERT INTO person (id, name) VALUES (7, 'imported');
		UPDATE item SET assignee = 1 WHERE key = 'SHOP-4';
		UPDATE item SET assignee = 4 WHERE key = 'SHOP-7';
		UPDATE item SET assignee = 7 WHERE key = 'SHOP-13';
		PRAGMA user_version = 4`); err != nil {
		t.Fatal(err)
	}
	if err := old.Close(); err != nil {
		t.Fatal(err)
	}
	d, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	sound(t, d)
	v := d.For(0, anyone)
	for id, who := range map[string]taskroll.Person{"SHOP-4": {ID: 1, Name: "robin", Gone: true}, "SHOP-7": {ID: 4, Name: "kim", Gone: true}, "SHOP-13": {ID: 7, Name: "imported", Gone: true}} {
		if it, _ := item(t, v, id); it.Assignee != who {
			t.Errorf("%s: %+v", id, it.Assignee)
		}
	}
	// Until the provider is known no login changes, and none leads in.
	if _, err := d.Owner(login("3")); !errors.Is(err, ErrNoUser) {
		t.Error(err)
	}
	if _, err := d.Link(1, login("5")); err == nil || !strings.Contains(err.Error(), "user adopt") {
		t.Error(err)
	}
	if _, err := d.SetActive(1, true); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Unlink(Identity{"", "3"}); err == nil || d.Adopted() == nil {
		t.Error("a login of no known provider was touched")
	}
	if n, err := d.Adopt(idp); err != nil || n != 2 {
		t.Fatal(err)
	}
	// Another provider at a later start gets none of them.
	if n, err := d.Adopt("https://sso.example.com"); err != nil || n != 0 || d.Adopted() != nil {
		t.Fatal(err)
	}
	if u, err := d.Owner(login("3")); err != nil || u.ID != 1 || !u.Active {
		t.Errorf("%+v %v", u, err)
	}
	if u, err := d.Owner(login("9")); err != nil || u.ID != 4 || u.Active {
		t.Errorf("%+v %v", u, err)
	}
	if u, err := d.AddUser(login("10"), "new"); err != nil || u.ID != 8 {
		t.Errorf("a number was used again: %+v %v", u, err)
	}
	if it, _ := item(t, v, "SHOP-4"); it.Assignee != (taskroll.Person{ID: 1, Name: "robin"}) {
		t.Errorf("%+v", it.Assignee)
	}
	sound(t, d)
}

// Whatever else happens to a task, it stays with its assignee.
func TestAssigneeStays(t *testing.T) {
	t.Parallel()
	d, _ := two(t)
	v := d.For(1, signIn(t, d, map[string]string{"sub-a": "robin", "sub-b": "kim"}))
	mustAssign(t, v, "SHOP-2", "me", "robin")
	mustAssign(t, v, "SHOP-3", "kim", "kim")
	still := func(when, id, who string) {
		t.Helper()
		if it, _ := item(t, v, id); it.Assignee.Name != who {
			t.Errorf("%s: %s is for %+v", when, id, it.Assignee)
		}
	}
	if err := reorder(v, "SHOP-3", taskroll.Place{First: true}); err != nil {
		t.Fatal(err)
	}
	still("sorted", "SHOP-3", "kim")
	del(t, v, "SHOP-2")
	restore(t, v, "SHOP-2")
	still("restored", "SHOP-2", "robin")
	del(t, v, "SHOP-1")
	restore(t, v, "SHOP-1")
	still("back with its epic", "SHOP-2", "robin")
	moved, err := v.Move("ana", "SHOP-2", "API", taskroll.Edit{Epic: "API-1"})
	if err != nil {
		t.Fatal(err)
	}
	still("moved", moved.ID, "robin")
	who := "kim"
	if moved, err = v.Move("ana", moved.ID, "SHOP", taskroll.Edit{Epic: "SHOP-1", Assignee: &who}); err != nil {
		t.Fatal(err)
	}
	still("moved and given away", moved.ID, "kim")
	if err := v.On(moved.ID, func(p *taskroll.Project, id string) error {
		_, err := p.Store("ana").Comment(id, "x")
		return err
	}); err != nil {
		t.Fatal(err)
	}
	still("commented", moved.ID, "kim")
	sound(t, d)
}

// The people of a project somebody may not see are not shown to them.
func TestPeopleOfAHiddenProject(t *testing.T) {
	t.Parallel()
	d, _ := two(t)
	signIn(t, d, map[string]string{"sub-a": "robin", "sub-b": "kim", "sub-c": "secret", "sub-d": "robin"})
	may := func(user int, key string) bool { return key == "API" && user != 2 || key != "API" && user <= 2 }
	robin, kim := d.For(1, may), d.For(2, may)
	if people, _, err := kim.People(""); err != nil || labels(people) != "kim robin" {
		t.Errorf("%s %v", labels(people), err)
	}
	if people, _, err := kim.People("API"); err == nil {
		t.Errorf("%v", people)
	}
	if people, _, err := robin.People(""); err != nil || labels(people) != "kim robin#1 robin#4 secret" {
		t.Errorf("%s %v", labels(people), err)
	}
	// Nor offered to those who see both, where they have no access.
	if people, _, err := robin.People("SHOP"); err != nil || labels(people) != "kim robin" {
		t.Errorf("%s %v", labels(people), err)
	}
	if err := assign(robin, "SHOP-2", "secret"); err == nil {
		t.Error("given to one who cannot see it")
	}
	for _, who := range []string{"secret", "#3", "robin#4"} {
		if err := assign(kim, "SHOP-2", who); err == nil || strings.Contains(strings.ReplaceAll(err.Error(), `"`+who+`"`, ""), "secret") || strings.Contains(err.Error(), "robin#1") {
			t.Errorf("%s: %v", who, err)
		}
	}
	// Two of one name where only one can be chosen: the name is enough.
	mustAssign(t, kim, "SHOP-2", "robin", "robin")
	// A task that goes where its assignee may not follow stays theirs.
	mustAssign(t, robin, "SHOP-3", "kim", "kim")
	moved, err := robin.Move("ana", "SHOP-3", "API", taskroll.Edit{Epic: "API-1"})
	if err != nil {
		t.Fatal(err)
	}
	if it, _ := item(t, robin, moved.ID); it.Assignee.Name != "kim" || !it.Assignee.Gone {
		t.Errorf("%+v", it.Assignee)
	}
}

// One who is stopped while others write is given no task after that.
func TestAssignAmongOtherWrites(t *testing.T) {
	t.Parallel()
	d, _ := two(t)
	v := d.For(1, signIn(t, d, map[string]string{"sub-a": "robin", "sub-b": "kim"}))
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Go(func() {
			for j := range 5 {
				who := []string{"robin", "kim", "none"}[(i+j)%3]
				if err := assign(v, []string{"SHOP-2", "SHOP-3", "API-2"}[i%3], who); err != nil && who != "kim" {
					t.Error(err)
				}
			}
		})
	}
	wg.Go(func() {
		if _, err := d.SetActive(2, false); err != nil {
			t.Error(err)
		}
	})
	wg.Wait()
	if err := assign(v, "SHOP-2", "kim"); err == nil {
		t.Error("given to one without access")
	}
	sound(t, d)
}

// A name that a file has is an account's only when there is no doubt.
func TestAssigneesInAnExport(t *testing.T) {
	t.Parallel()
	d, _ := two(t)
	v := d.For(1, signIn(t, d, map[string]string{"sub-a": "robin", "sub-b": "kim", "sub-c": "twin", "sub-d": "twin"}))
	mustAssign(t, v, "SHOP-2", "me", "robin")
	mustAssign(t, v, "SHOP-3", "kim", "kim")
	third := add(t, d, "SHOP", taskroll.NewTask{Title: "third"})
	mustAssign(t, v, third, "#3", "twin#3")
	dir := export(t, d, "SHOP")
	files := tree(t, dir)
	var all string
	for _, text := range files {
		all += text
	}
	if !strings.Contains(all, `"assignee":"robin"`) || !strings.Contains(all, `"assignee":"twin"`) || strings.Contains(all, "sub-") || strings.Contains(all, "#3") {
		t.Errorf("the export: %s", files["data/SHOP-1.jsonl"])
	}
	p, err := taskroll.OpenProject(dir)
	if err != nil {
		t.Fatal(err)
	}
	if x, err := p.Index(); err != nil || taskroll.Check(x.Files) != nil {
		t.Errorf("%v %v", err, taskroll.Check(x.Files))
	}

	names := map[string]string{"x-1": "ROBIN", "x-2": "kim", "x-3": "twin", "x-4": "twin"}
	back := created(t)
	may := signIn(t, back, names)
	res, err := back.Import("SHOP", dir, "", may, nil)
	if err != nil {
		t.Fatal(err)
	}
	if want := []ImportedPerson{{"robin", 1, false}, {"kim", 1, true}, {"twin", 1, false}}; !slices.Equal(res.People, want) {
		t.Errorf("%+v", res.People)
	}
	bv := back.For(1, may)
	for id, want := range map[string]taskroll.Person{"SHOP-2": {Name: "robin", ID: 5, Gone: true}, "SHOP-3": {Name: "kim", ID: 2}, third: {Name: "twin", ID: 6, Gone: true}} {
		if it, _ := item(t, bv, id); it.Assignee != want {
			t.Errorf("%s: %+v", id, it.Assignee)
		}
	}
	// Signing in with the name later takes nothing over.
	if _, err := back.AddUser(login("x-5"), "robin"); err != nil {
		t.Fatal(err)
	}
	if it, _ := item(t, bv, "SHOP-2"); it.Assignee.ID != 5 || !it.Assignee.Gone {
		t.Errorf("%+v", it.Assignee)
	}
	if people, _, err := back.For(0, anyone).People("SHOP"); err != nil || len(people) != 5 {
		t.Errorf("%+v %v", people, err)
	}
	if err := assign(bv, "SHOP-2", "#5"); err == nil {
		t.Error("a name without a login can be chosen")
	}
	mustAssign(t, bv, "SHOP-2", "none", "")
	sound(t, back)

	// On a server that knows nobody everything is kept, and goes out again.
	empty := created(t)
	if _, err := empty.Import("SHOP", dir, "", anyone, nil); err != nil {
		t.Fatal(err)
	}
	sameTrees(t, files, tree(t, export(t, empty, "SHOP")))
	if _, err := empty.Board(0, anyone).DeleteProject("SHOP", "SHOP"); err != nil {
		t.Fatal(err)
	}
	if again, err := empty.Import("SHOP", dir, "", anyone, nil); err != nil || len(again.People) != 3 {
		t.Errorf("%+v %v", again.People, err)
	}
	var n int
	if err := empty.sql.QueryRow(`SELECT count(*) FROM person`).Scan(&n); err != nil || n != 3 {
		t.Errorf("%d people, %v", n, err)
	}
}

// An import gives nothing to one off the list, nor to an account that only has
// the same number as one without a name elsewhere.
func TestImportGivesToTheListed(t *testing.T) {
	t.Parallel()
	d, _ := two(t)
	v := d.For(1, signIn(t, d, map[string]string{"sub-a": "robin", "sub-b": ""}))
	mustAssign(t, v, "SHOP-2", "me", "robin")
	mustAssign(t, v, "SHOP-3", "account 2", "account 2")
	dir := export(t, d, "SHOP")
	for name, c := range map[string]struct {
		listed []int
		want   []ImportedPerson
	}{
		"all listed":       {[]int{1, 2, 3}, []ImportedPerson{{"robin", 1, false}, {"account 2", 1, false}}},
		"one is off":       {[]int{1, 2}, []ImportedPerson{{"robin", 1, true}, {"account 2", 1, false}}},
		"both are off":     {[]int{2}, []ImportedPerson{{"robin", 1, false}, {"account 2", 1, false}}},
		"nobody is listed": {nil, []ImportedPerson{{"robin", 1, false}, {"account 2", 1, false}}},
	} {
		back := created(t)
		signIn(t, back, map[string]string{"x-1": "robin", "x-2": "", "x-3": "robin"})
		may := func(user int, _ string) bool { return slices.Contains(c.listed, user) }
		res, err := back.Import("SHOP", dir, "", may, nil)
		if err != nil || !slices.Equal(res.People, c.want) {
			t.Errorf("%s: %+v %v", name, res.People, err)
		}
		sound(t, back)
	}
}

// The archive is a line of text per task, and an export has it.
func TestArchivedAssignee(t *testing.T) {
	t.Parallel()
	d, _ := two(t)
	v := d.For(1, signIn(t, d, map[string]string{"sub-a": "robin"}))
	mustAssign(t, v, "API-2", "me", "robin")
	p := mustProject(t, d, "API")
	for _, id := range []string{"API-2", "API-3"} {
		if _, err := p.Store("ana").SetStatus(id, "done", ""); err != nil {
			t.Fatal(err)
		}
	}
	if res, err := p.Archive("v1", time.Now()); err != nil || res.Epics != 1 {
		t.Fatalf("%+v %v", res, err)
	}
	var all strings.Builder
	for _, text := range tree(t, export(t, d, "API")) {
		all.WriteString(text)
	}
	if !strings.Contains(all.String(), "Assignee: robin") {
		t.Error("the export does not say whose the archived task was")
	}
}

// Deleting a project leaves the people, whom other projects know too.
func TestDeleteAProjectWithAssignees(t *testing.T) {
	t.Parallel()
	d, _ := two(t)
	may := signIn(t, d, map[string]string{"sub-a": "robin"})
	v := d.For(1, may)
	mustAssign(t, v, "SHOP-2", "me", "robin")
	mustAssign(t, v, "API-2", "me", "robin")
	if _, err := d.Board(1, may).DeleteProject("SHOP", "SHOP"); err != nil {
		t.Fatal(err)
	}
	if it, _ := item(t, v, "API-2"); it.Assignee.Name != "robin" {
		t.Errorf("%+v", it.Assignee)
	}
	sound(t, d)
}

// A database that has been opened by this version is refused by an older one,
// whose version it says it is not.
func TestNewerDatabaseIsRefused(t *testing.T) {
	t.Parallel()
	dir := oldCopy(t, "v3")
	d, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.sql.Exec(fmt.Sprintf(`PRAGMA user_version = %d`, len(migrations)+1)); err != nil {
		t.Fatal(err)
	}
	if err := d.Close(); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(filepath.Join(dir, FileName))
	if err != nil {
		t.Fatal(err)
	}
	if d, err := Open(dir); err == nil {
		_ = d.Close()
		t.Error("opened a newer database")
	}
	if after, err := os.ReadFile(filepath.Join(dir, FileName)); err != nil || string(after) != string(before) {
		t.Errorf("it was changed, %v", err)
	}
}

// A failure after the choice leaves nothing of it.
func TestAssignIsUndoneWithTheRest(t *testing.T) {
	t.Parallel()
	d, _ := two(t)
	v := d.For(1, signIn(t, d, map[string]string{"sub-a": "robin"}))
	before := dump(t, d.sql)
	who, size := "me", "ENORMOUS"
	err := v.On("SHOP-2", func(p *taskroll.Project, id string) error {
		_, err := p.Edit("ana", id, taskroll.Edit{Assignee: &who, Size: &size})
		return err
	})
	var n int
	if err2 := d.sql.QueryRow(`SELECT count(*) FROM item WHERE assignee IS NOT NULL`).Scan(&n); err == nil || err2 != nil || n != 0 || dump(t, d.sql) != before {
		t.Errorf("%v; %d assigned, %v", err, n, err2)
	}
}

func TestTakeName(t *testing.T) {
	t.Parallel()
	d, _ := two(t)
	signIn(t, d, map[string]string{"a": "robin", "b": "kim"})
	for _, name := range []string{"robin", "ROBIN", " robin ", "\uff52obin"} {
		if _, err := d.TakeName(2, name); !errors.Is(err, ErrNameTaken) {
			t.Errorf("%q: %v", name, err)
		}
	}
	for _, name := range []string{"robin\uff03\uff13", "account \uff13", ""} {
		if u, err := d.TakeName(2, name); err == nil {
			t.Errorf("%q is taken: %+v", name, u)
		}
	}
	for typed, want := range map[string]string{"KIM": "KIM", "Jose\u0301  B": "Jos\u00e9 B"} {
		if u, err := d.TakeName(2, typed); err != nil || u.Name != want {
			t.Errorf("%q: %+v %v", typed, u, err)
		}
	}
	if _, err := d.Rename(2, "robin"); err != nil {
		t.Errorf("whoever runs the server can give two people one name: %v", err)
	}
}
