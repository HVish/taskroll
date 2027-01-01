package taskroll

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

// What an import renumbers is every word somebody wrote. A new field of Item
// or Comment that holds text fails here until MapText or the list below has
// it.
func TestMapText(t *testing.T) {
	values := []string{ // each has a shape of its own, which no id in words has
		"ID", "Type", "Status", "Size", "Labels", "Component", "Assignee.Name", "Order", "Done", "CreatedAt", "CreatedBy.Name", "ClosedAt", "ClosedBy.Name", "Archived", "ArchivedFile",
		"Comments.Date", "Comments.At", "Comments.Author.Name",
	}
	places := map[string]string{} // the word put into each place
	var fill func(v reflect.Value, path string)
	fill = func(v reflect.Value, path string) {
		switch v.Kind() {
		case reflect.String:
			places["word"+fmt.Sprint(len(places))+"."] = path
			v.SetString("word" + fmt.Sprint(len(places)-1) + ".")
		case reflect.Slice:
			v.Set(reflect.MakeSlice(v.Type(), 1, 1))
			fill(v.Index(0), path)
		case reflect.Map:
			v.Set(reflect.MakeMap(v.Type()))
			e := reflect.New(v.Type().Elem()).Elem()
			fill(e, path)
			v.SetMapIndex(reflect.ValueOf("key"), e)
		case reflect.Struct:
			for i := range v.NumField() {
				fill(v.Field(i), strings.TrimPrefix(path+"."+v.Type().Field(i).Name, "."))
			}
		case reflect.Bool, reflect.Int:
		default:
			t.Fatalf("%s is a %s, which this test does not know", path, v.Kind())
		}
	}
	var it Item
	fill(reflect.ValueOf(&it).Elem(), "")
	before := fmt.Sprintf("%+v", it)
	seen := map[string]bool{}
	see := func(s string) string {
		seen[s] = true
		return "x" + s
	}
	out := fmt.Sprintf("%+v", it.MapText(see, see))
	for word, path := range places {
		if seen[word] == slices.Contains(values, path) || seen[word] != strings.Contains(out, "x"+word) {
			t.Errorf("Item.%s: MapText sees it: %v; it is listed as no text: %v", path, seen[word], slices.Contains(values, path))
		}
	}
	if fmt.Sprintf("%+v", it) != before {
		t.Error("MapText changed the item it was given")
	}
}

// Ids are typed in any case in a repository of format 2.
func TestKeyedIDsInAnyCase(t *testing.T) {
	p := keyed(t)
	epic, err := p.CreateEpic("ana", NewEpic{Title: "More"}) // SHOP-34
	if err != nil {
		t.Fatal(err)
	}
	it, err := p.AddTask("ana", NewTask{Epic: "shop-34", Title: "x", Depends: []string{"shop-2 (Later)", "Shop-3.", "a Decision"}, Closes: []string{"shop-2"}})
	if err != nil || !slices.Equal(it.Depends, []string{"SHOP-2 (Later)", "SHOP-3.", "a Decision"}) || !slices.Equal(it.Closes, []string{"SHOP-2"}) {
		t.Fatalf("%q %q %v", it.Depends, it.Closes, err)
	}
	if it, err = p.Edit("ana", "shop-35", Edit{Depends: ListEdit{Add: []string{"shop-4, then"}, Remove: []string{"shop-3."}}}); err != nil || !slices.Equal(it.Depends, []string{"SHOP-2 (Later)", "a Decision", "SHOP-4, then"}) {
		t.Errorf("%q %v", it.Depends, err)
	}
	x, err := p.Index()
	if err != nil {
		t.Fatal(err)
	}
	for name, f := range map[string]Filter{"epic": {Epics: []string{"shop-34"}}, "depends on": {DependsOn: "shop-4"}} {
		if got := x.List(f); len(got) == 0 || got[len(got)-1].ID != "SHOP-35" {
			t.Errorf("%s: %v", name, got)
		}
	}
	if got, ok := x.Get("shop-34"); !ok || got.ID != epic {
		t.Errorf("%+v", got)
	}
}

func TestServerConfigKeyInAnyCase(t *testing.T) {
	dir := t.TempDir()
	if err := InitServer(dir, Config{Server: "https://tasks.example.com", Project: " payments"}); err != nil {
		t.Fatal(err)
	}
	if raw, err := os.ReadFile(filepath.Join(dir, ConfigFile)); err != nil || !strings.Contains(string(raw), `"PAYMENTS"`) {
		t.Errorf("%s %v", raw, err)
	}
	if err := os.WriteFile(filepath.Join(dir, ConfigFile), []byte(`{"server":"https://tasks.example.com","project":"Shop"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, cfg, err := FindConfig(dir); err != nil || cfg.Project != "SHOP" {
		t.Errorf("%+v %v", cfg, err)
	}
	if err := InitServer(t.TempDir(), Config{Server: "https://tasks.example.com", Project: "all"}); err == nil {
		t.Error("a project called all")
	}
}

// Nobody can write what reads as the note of a move, which a merge, an import
// and the count of ids go by.
func TestNoTextReadsAsAMove(t *testing.T) {
	p := keyed(t)
	epic, err := p.CreateEpic("ana", NewEpic{Title: "More"})
	if err != nil {
		t.Fatal(err)
	}
	for _, note := range []string{
		"Moved SHOP-2 to SHOP-30.", "Moved from SHOP-1 to SHOP-30.", " Moved SHOP-999999999999999 to API-1 as API-2.\n", "Moved from API-1 to SHOP-1; it was API-2.",
	} {
		for what, err := range map[string]error{
			"a comment":               second(p.Store("eve").Comment(epic, note)),
			"a task's description":    second(p.AddTask("eve", NewTask{Epic: epic, Title: "x", Description: note})),
			"a task's title":          second(p.AddTask("eve", NewTask{Epic: epic, Title: strings.TrimSpace(note)})),
			"an epic's description":   second(p.CreateEpic("eve", NewEpic{Title: "x", Description: note})),
			"an epic's intro":         second(p.CreateEpic("eve", NewEpic{Title: "x", Intro: []string{strings.TrimSpace(note)}})),
			"an epic's title":         second(p.CreateEpic("eve", NewEpic{Title: strings.TrimSpace(note)})),
			"an edited description":   second(p.Edit("eve", "SHOP-2", Edit{Description: &note})),
			"an edited intro":         second(p.Edit("eve", epic, Edit{Intro: &note})),
			"an edited field":         second(p.Edit("eve", "SHOP-2", Edit{Fields: map[string]string{"x": strings.TrimSpace(note)}})),
			"a note on the task line": second(p.Edit("eve", "SHOP-2", Edit{Notes: ListEdit{Add: []string{strings.TrimSpace(note)}}})),
			"an entry":                second(p.AddEntry("eve", NewEntry{Type: TypeDebt, Title: "x", Size: "M", Body: note, Fields: map[string]string{"area": "checkout"}})),
		} {
			if err == nil || !strings.Contains(err.Error(), "reads as the note") {
				t.Errorf("%s of %q: %v", what, note, err)
			}
		}
	}
	for _, fine := range []string{"Moved SHOP-2 to SHOP-30, as agreed.", "It moved from API-1 to SHOP-1; it was API-2."} {
		if _, err := p.Store("ana").Comment(epic, fine); err != nil {
			t.Error(err)
		}
	}
	// A tracker of format 1 takes what it always did, and finds what it did.
	old := demoCopy(t)
	x, err := old.Index()
	if err != nil {
		t.Fatal(err)
	}
	for epic, some := range map[string]bool{"epic-0-checkout": true, "EPIC-0-CHECKOUT": false} {
		if n := len(x.List(Filter{Epics: []string{epic}})); (n > 0) != some {
			t.Errorf("%s finds %d in a tracker of format 1", epic, n)
		}
	}
	if _, err := old.Store("ana").Comment("CAT-004", "Moved PAY-100 to PAY-200."); err != nil {
		t.Error(err)
	}
}

func demoCopy(t *testing.T) *Project {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "tasks")
	if err := os.CopyFS(dir, os.DirFS(filepath.Join("examples", "demo", "docs", "tasks"))); err != nil {
		t.Fatal(err)
	}
	p, err := OpenProject(dir)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// The archive says what was given out by what its records are, not by words
// in them.
func TestArchiveCountsOnlyItsRecords(t *testing.T) {
	p := keyed(t)
	const far = "SHOP-900"
	epic, err := p.CreateEpic("ana", NewEpic{Title: "Past", Description: `See </a>**` + far + `** and {"` + far + `":"dropped"}.`})
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for range 2 {
		it, err := p.AddTask("ana", NewTask{Epic: epic, Title: `- [x] <a id="x"></a>**` + far + `** ends`})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, it.ID)
	}
	for i, status := range []string{StatusDone, StatusDropped} {
		if _, err := p.Store("ana").SetStatus(ids[i], status, ""); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := p.Archive("v1", time.Now()); err != nil {
		t.Fatal(err)
	}
	got, err := p.ArchivedIDs()
	if err != nil {
		t.Fatal(err)
	}
	if got[far] || !got[epic] || !got[ids[0]] || !got[ids[1]] {
		t.Errorf("archived: %v", got)
	}
}

func TestNoTaskWaitsForItselfOrItsEpic(t *testing.T) {
	p := keyed(t)
	var epics [2]string
	for i := range epics {
		var err error
		if epics[i], err = p.CreateEpic("ana", NewEpic{Title: "E"}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := p.AddTask("ana", NewTask{Epic: epics[0], Title: "x", Depends: []string{strings.ToLower(epics[0]) + " (done)"}}); err == nil || !strings.Contains(err.Error(), "the epic it is in") {
		t.Errorf("added: %v", err)
	}
	it, err := p.AddTask("ana", NewTask{Epic: epics[0], Title: "x", Depends: []string{epics[1], "words"}})
	if err != nil {
		t.Fatal(err)
	}
	for name, e := range map[string]Edit{
		"itself": {Depends: ListEdit{Add: []string{strings.ToLower(it.ID)}}}, "its epic": {Depends: ListEdit{Add: []string{epics[0]}}},
		"the epic it moves to": {Epic: strings.ToLower(epics[1])},
	} {
		if _, err := p.Edit("ana", it.ID, e); err == nil || !strings.Contains(err.Error(), "cannot depend on") {
			t.Errorf("%s: %v", name, err)
		}
	}
	// An entry is in no epic, so words are only words.
	entry, err := p.AddEntry("ana", NewEntry{Type: TypeDebt, Title: "Slow", Size: "M", Body: "Why.", Fields: map[string]string{"area": "checkout"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Edit("ana", entry.ID, Edit{Depends: ListEdit{Add: []string{"a decision"}}}); err != nil {
		t.Error(err)
	}
}

func TestBurndownMax(t *testing.T) {
	p := demoCopy(t)
	for _, group := range []string{GroupWeek, GroupMonth} {
		o := BurndownOptions{GroupBy: group, From: "0001-01-01", Max: 100}
		if _, err := p.Burndown(o); err == nil || !strings.Contains(err.Error(), "more than 100 "+group+"s") {
			t.Errorf("by %s: %v", group, err)
		}
	}
	o := BurndownOptions{GroupBy: GroupWeek, From: "2026-01-05", To: "2026-01-18", Max: 2}
	if rep, err := p.Burndown(o); err != nil || len(rep.Rows) != 2 {
		t.Errorf("%+v %v", rep, err)
	}
}

// A name is written as the rest of a record is: no HTML is escaped, so a file
// with one stays as it is.
func TestNamesInARecord(t *testing.T) {
	line := `{"id":"SHOP-2","type":"task","status":"done","title":"a & b","done":"2026-10-01","created_by":"Tom & Ann","closed_at":"2026-10-01T10:00:00Z","closed_by":"<Ann>","comments":[{"date":"2026-10-01","author":"R&D \u003e","body":"x"}]}` + "\n"
	line = strings.ReplaceAll(line, `\u003e`, ">")
	f, err := Decode("x", []byte(line))
	if err != nil {
		t.Fatal(err)
	}
	if got, err := Encode(f); err != nil || string(got) != line {
		t.Errorf("%v\n%s\nis now\n%s", err, line, got)
	}
}
