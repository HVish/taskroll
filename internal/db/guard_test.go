package db

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/hvish/taskroll"
)

// rewrite changes the records of one file of an export by hand.
func rewrite(t *testing.T, dir, name string, change func(f *taskroll.File)) {
	t.Helper()
	f, err := taskroll.LoadFile(filepath.Join(taskroll.DataDir(dir), name+".jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	change(f)
	if err := f.Save(); err != nil {
		t.Fatal(err)
	}
}

func said(body string) taskroll.Comment {
	return taskroll.Comment{Date: "2026-12-01", Author: taskroll.Person{Name: "eve"}, Body: body}
}

func TestKeysInAnyCase(t *testing.T) {
	t.Parallel()
	d, v := two(t)
	if err := v.NewProject(" payments", "Payments"); err != nil {
		t.Fatal(err)
	}
	if err := v.Rename("Payments", "Paying"); err != nil {
		t.Fatal(err)
	}
	if p, err := v.Project("pAYMENTS"); err != nil || p.Settings.Key != "PAYMENTS" || p.Settings.Name != "Paying" {
		t.Errorf("%+v %v", p, err)
	}
	for _, all := range []string{"", "all", "ALL"} {
		if _, in, err := v.Index(all); err != nil || len(in) != 3 {
			t.Errorf("%q: %d projects %v", all, len(in), err)
		}
	}
	id := add(t, d, "SHOP", taskroll.NewTask{Title: "x", Depends: []string{"api-2 (After launch)", "api-3."}})
	it, x := item(t, v, id)
	if ids, prose := x.Blockers(it); !slices.Equal(it.Depends, []string{"API-2 (After launch)", "API-3."}) || !slices.Equal(ids, []string{"API-2", "API-3"}) || len(prose) != 0 {
		t.Errorf("%q waits for %v %v", it.Depends, ids, prose)
	}
	if moved, err := v.Move("ana", "shop-2", "api", taskroll.Edit{Epic: "api-1"}); err != nil || moved.ID != "API-4" {
		t.Errorf("%+v %v", moved, err)
	}
	out := filepath.Join(t.TempDir(), "x")
	if err := d.Export("shop", out); err != nil {
		t.Fatal(err)
	}
	if _, err := created(t).Import("shop", out, "", anyone, nil); err != nil {
		t.Error(err)
	}
}

func TestSettingsAreReplaced(t *testing.T) {
	t.Parallel()
	d, v := two(t)
	p := mustProject(t, d, "SHOP")
	size := "L"
	if _, err := p.Edit("ana", "SHOP-2", taskroll.Edit{Size: &size}); err != nil {
		t.Fatal(err)
	}
	raw, err := d.Settings("shop")
	if err != nil || !strings.Contains(string(raw), `"key": "SHOP"`) {
		t.Fatalf("%s %v", raw, err)
	}
	with := func(from, to string) []byte {
		t.Helper()
		if !strings.Contains(string(raw), from) {
			t.Fatalf("no %s in %s", from, raw)
		}
		return []byte(strings.Replace(string(raw), from, to, 1))
	}
	for name, c := range map[string]struct {
		raw  []byte
		says string
	}{
		"another key":            {with(`"key": "SHOP"`, `"key": "OTHER"`), "the key of SHOP does not change"},
		"another format":         {[]byte(`{"format": 1, "name": "x"}`), "format"},
		"a newer format":         {with(`"format": 2`, `"format": "2.9"`), "upgrade taskroll"},
		"no name":                {with(`"name": "Web shop"`, `"name": ""`), "needs a name"},
		"an unknown setting":     {with(`"key": "SHOP"`, `"key": "SHOP", "colour": 1`), "colour"},
		"not JSON":               {[]byte("sizes"), "invalid"},
		"no size for a record":   {with(`"L"`, `"XL"`), `SHOP-2: size "L"`},
		"a size that is not one": {with(`"L"`, `"large"`), "large"},
	} {
		if err := d.SetSettings("SHOP", c.raw); err == nil || !strings.Contains(err.Error(), c.says) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if again, err := d.Settings("SHOP"); err != nil || string(again) != string(raw) {
		t.Errorf("a refused change was kept: %s %v", again, err)
	}
	if err := d.SetSettings("SHOP", raw); err != nil {
		t.Errorf("what was printed: %v", err)
	}

	// A server that is running goes by the new ones, even in a write that
	// began by the old.
	if err := d.SetSettings("SHOP", with(`"S"`, `"XS"`)); err != nil {
		t.Fatal(err)
	}
	small := "S"
	if _, err := p.Edit("ana", "SHOP-3", taskroll.Edit{Size: &small}); err == nil || !strings.Contains(err.Error(), `size "S" is not one of XS`) {
		t.Errorf("a size that is gone, by the settings from before: %v", err)
	}
	if _, err := p.Store("ana").Comment("SHOP-3", "still fine"); err != nil {
		t.Error(err)
	}
	if got := mustProject(t, d, "SHOP"); got.Settings.Sizes[0].Name != "XS" {
		t.Errorf("%+v", got.Settings.Sizes)
	}
	if _, err := d.Settings("NONE"); err == nil {
		t.Error("settings of no project")
	}

	// A record that did not pass before is no reason to refuse.
	if _, err := d.sql.Exec(`UPDATE project SET settings = replace(settings, '"L"', '"XL"') WHERE key = 'SHOP'`); err != nil {
		t.Fatal(err)
	}
	now, err := d.Settings("SHOP")
	if err != nil {
		t.Fatal(err)
	}
	if err := d.SetSettings("SHOP", []byte(strings.Replace(string(now), `"XS"`, `"S"`, 1))); err != nil {
		t.Error(err)
	}
	if it, _ := item(t, v, "SHOP-2"); it.Size != "L" {
		t.Errorf("%+v", it)
	}
}

// The entries of a collection need the collection.
func TestSettingsKeepCollections(t *testing.T) {
	t.Parallel()
	d, p, _ := imported(t)
	raw, err := d.Settings("SHOP")
	if err != nil {
		t.Fatal(err)
	}
	without := p.Settings
	i := strings.Index(string(raw), `"collections": [`)
	if len(without.Collections) == 0 || i < 0 {
		t.Fatal("the demo has no collections")
	}
	err = d.SetSettings("SHOP", []byte(string(raw)[:i]+`"collections": []}`))
	if err == nil || !strings.Contains(err.Error(), "no collection of the type") {
		t.Errorf("%v", err)
	}
	dir := without.Collections[0].Dir
	err = d.SetSettings("SHOP", []byte(strings.Replace(string(raw), `"dir": "`+dir+`"`, `"dir": "elsewhere"`, 1)))
	if err == nil || !strings.Contains(err.Error(), "kept in the collection "+dir) {
		t.Errorf("%v", err)
	}
}

// All projects are exported as of one moment, whatever moves meanwhile.
func TestExportAll(t *testing.T) {
	t.Parallel()
	d, v := two(t)
	stop, done := make(chan bool), make(chan bool)
	go func() {
		defer close(done)
		for i := 0; ; i++ {
			select {
			case <-stop:
				return
			default:
			}
			key := []string{"API", "SHOP"}[i%2]
			if _, err := v.Move("ana", "SHOP-2", key, taskroll.Edit{Epic: key + "-1"}); err != nil {
				t.Error(err)
				return
			}
		}
	}()
	var out string
	for range 10 {
		out = filepath.Join(t.TempDir(), "all")
		keys, err := d.ExportAll(out)
		if err != nil || !slices.Equal(keys, []string{"API", "SHOP"}) {
			t.Fatalf("%v %v", keys, err)
		}
		found := 0
		for _, key := range keys {
			for name, text := range tree(t, filepath.Join(out, key)) {
				if strings.HasPrefix(name, "data/") {
					found += strings.Count(text, `"title":"SHOP first"`)
				}
			}
		}
		if found != 1 {
			t.Fatalf("the task that moves is there %d times", found)
		}
	}
	close(stop)
	<-done
	again := created(t)
	for _, key := range []string{"SHOP", "API"} {
		if _, err := again.Import(key, filepath.Join(out, key), "", anyone, nil); err != nil {
			t.Fatal(err)
		}
	}
	item(t, again.For(0, anyone), "SHOP-2")
	if _, err := d.ExportAll(out); err == nil {
		t.Error("wrote over an export")
	}
}

func TestImportRenumbersFields(t *testing.T) {
	t.Parallel()
	src := archivedDemo(t)
	p, err := taskroll.OpenProject(src)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Edit("ana", "CAT-004", taskroll.Edit{Fields: map[string]string{"source": "from CAT-003"}}); err != nil {
		t.Fatal(err)
	}
	d := created(t)
	res, err := d.Import("SHOP", src, "", anyone, nil)
	if err != nil {
		t.Fatal(err)
	}
	ids := map[string]string{}
	for _, id := range res.IDs {
		ids[id[0]] = id[1]
	}
	if it, _ := item(t, d.For(0, anyone), ids["CAT-004"]); it.Fields["source"] != "from "+ids["CAT-003"] {
		t.Errorf("CAT-003 is %s, and the field reads %q", ids["CAT-003"], it.Fields["source"])
	}
	// A word there that is a new id is as wrong as anywhere else.
	if _, err := p.Edit("ana", "CAT-004", taskroll.Edit{Fields: map[string]string{"source": "SAV-3 in the old tool"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Import("SAV", src, "", anyone, nil); err == nil || !strings.Contains(err.Error(), "CAT-004 mentions SAV-3") {
		t.Errorf("%v", err)
	}
	// So is a field whose pattern has no room for the new id.
	if _, err := p.Edit("ana", "CAT-004", taskroll.Edit{Fields: map[string]string{"source": "CAT-003"}}); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(src, taskroll.SettingsFile)
	raw, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	changed := strings.Replace(string(raw), `"fields": [`, `"fields": [{"key": "source", "label": "Source", "pattern": "^[A-Z]+-[0-9]{3}$"},`, 1)
	if changed == string(raw) {
		t.Fatalf("no fields in %s", raw)
	}
	if err := os.WriteFile(file, []byte(changed), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Import("API", src, "", anyone, nil); err == nil || !strings.Contains(err.Error(), "with the new ids in place") {
		t.Errorf("%v", err)
	}
}

// What a comment says of a former id counts only where that can be true.
func TestImportFormerIDs(t *testing.T) {
	t.Parallel()
	d, _ := two(t)
	api, shop := export(t, d, "API"), export(t, d, "SHOP")
	forge := func(body string) string {
		t.Helper()
		dir := filepath.Join(t.TempDir(), "x")
		if err := os.CopyFS(dir, os.DirFS(shop)); err != nil {
			t.Fatal(err)
		}
		rewrite(t, dir, "SHOP-1", func(f *taskroll.File) { f.Items[0].Comments = append(f.Items[0].Comments, said(body)) })
		return dir
	}
	for name, c := range map[string]struct{ body, id, leads string }{
		"an item that is there":     {"Moved from API-1 to SHOP-1; it was API-2.", "API-2", "API-2"},
		"one still to be given out": {"Moved from API-1 to SHOP-1; it was API-9.", "API-9", ""},
		"its own, to be given out":  {"Moved from SHOP-9 to API-1; it was SHOP-8.", "SHOP-8", ""},
		"of another than it left":   {"Moved from OPS-1 to SHOP-1; it was API-9.", "API-9", ""},
		"of a project not here":     {"Moved from OPS-1 to SHOP-1; it was OPS-2.", "OPS-2", "SHOP-2"},
	} {
		n := created(t)
		if _, err := n.Import("API", api, "", anyone, nil); err != nil {
			t.Fatal(err)
		}
		if _, err := n.Import("SHOP", forge(c.body), "", anyone, nil); err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		leads := ""
		_ = n.For(0, anyone).On(c.id, func(_ *taskroll.Project, id string) error { leads = id; return nil })
		if leads != c.leads {
			t.Errorf("%s: %s leads to %q", name, c.id, leads)
		}
	}
}

func TestImportRefusesNumbersNobodyCounted(t *testing.T) {
	t.Parallel()
	d, _ := two(t)
	shop := export(t, d, "SHOP")
	rewrite(t, shop, "SHOP-1", func(f *taskroll.File) {
		f.Epic.Comments = append(f.Epic.Comments, said("Moved SHOP-999999999999999 to API-1 as API-2."))
	})
	n := created(t)
	if _, err := n.Import("SHOP", shop, "", anyone, nil); err == nil || !strings.Contains(err.Error(), "it gave out SHOP-999999999999999") {
		t.Errorf("%v", err)
	}

	// Words in what is archived are not numbers given out.
	p := mustProject(t, d, "SHOP")
	text := "see </a>**SHOP-999999999999999**"
	if _, err := p.Edit("eve", "SHOP-1", taskroll.Edit{Intro: &text}); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"SHOP-2", "SHOP-3"} {
		if _, err := p.Store("ana").SetStatus(id, "done", ""); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := p.Archive("v1", time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err := n.Import("SHOP", export(t, d, "SHOP"), "", anyone, nil); err != nil {
		t.Fatal(err)
	}
	if id, err := mustProject(t, n, "SHOP").CreateEpic("ana", taskroll.NewEpic{Title: "after"}); err != nil || id != "SHOP-4" {
		t.Errorf("%s %v", id, err)
	}
}

func TestImportTakesOnlyPlainFiles(t *testing.T) {
	t.Parallel()
	d, _ := two(t)
	secret := filepath.Join(t.TempDir(), "secret.txt")
	if err := os.WriteFile(secret, []byte("root:secret-line:0\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"taskroll.json", "data/debt.jsonl", "data/SHOP-1.jsonl", "archive/2026-Q4.jsonl", "archive"} {
		dir := export(t, d, "SHOP")
		path := filepath.Join(dir, filepath.FromSlash(name))
		_ = os.Remove(path)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(secret, path); err != nil {
			t.Fatal(err)
		}
		_, err := created(t).Import("SHOP", dir, "", anyone, nil)
		if err == nil || !strings.Contains(err.Error(), "is not a") || strings.Contains(err.Error(), "secret-line") {
			t.Errorf("%s: %v", name, err)
		}
	}
	dir := export(t, d, "SHOP")
	if err := os.Truncate(filepath.Join(dir, "data", "SHOP-1.jsonl"), maxFile+1); err != nil { // sparse
		t.Fatal(err)
	}
	if _, err := created(t).Import("SHOP", dir, "", anyone, nil); err == nil || !strings.Contains(err.Error(), "larger than") {
		t.Errorf("%v", err)
	}
}

// A change that loses an item, rather than archiving or moving it, is a bug
// somewhere, and is not saved.
func TestSaveLosesNoItem(t *testing.T) {
	t.Parallel()
	d, v := two(t)
	p := mustProject(t, d, "SHOP")
	for name, c := range map[string]func(f *taskroll.File) taskroll.Change{
		"left out": func(f *taskroll.File) taskroll.Change { return taskroll.Change{Files: []*taskroll.File{f}} },
		"left out while another is archived": func(f *taskroll.File) taskroll.Change {
			return taskroll.Change{Files: []*taskroll.File{f}, Archive: "2026-Q4.jsonl", Lines: []string{`{"id":"SHOP-9"}`}}
		},
	} {
		err := p.Records.Write(func(w *taskroll.Writing) (taskroll.Change, error) {
			f := w.Files[0]
			f.Items = f.Items[1:]
			return c(f), nil
		})
		if err == nil || !strings.Contains(err.Error(), "SHOP-2") {
			t.Errorf("%s: %v", name, err)
		}
	}
	item(t, v, "SHOP-2")
}
