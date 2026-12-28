package cli

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/spf13/cobra"

	"github.com/hvish/taskroll"
	"github.com/hvish/taskroll/internal/db"
	"github.com/hvish/taskroll/internal/web"
)

func served1(t *testing.T, v *db.View, args ...string) (string, error) {
	t.Helper()
	ran, err := runServed(v, "ana", web.CommandRequest{Args: args, Project: "shop"})
	return ran.Output, err
}

// newStore is a data directory with an empty project SHOP.
func newStore(t *testing.T) (dir string, d *db.DB, all *db.View) {
	t.Helper()
	dir = t.TempDir()
	d, err := db.Create(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	all = d.For("", everything)
	if err := all.NewProject("SHOP", "Web shop"); err != nil {
		t.Fatal(err)
	}
	return dir, d, all
}

// trackerWith is an empty tracker of format 1 with some settings.
func trackerWith(t *testing.T, settings string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "data"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "taskroll.json"), []byte(`{"format":1,`+settings+`}`), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

// A field, a marker or an entry's key can have the name of any flag. The
// commands keep theirs, and the field is set by --field.
func TestFieldsNamedLikeFlags(t *testing.T) {
	names := []string{"component", "title", "help", "project", "epic", "field", "no_blocker", "size", "phase", "body", "body_file", "slug", "json"}
	var fields, keys []string
	for _, n := range names {
		fields = append(fields, `{"key":"`+n+`","label":"X `+n+`"}`)
		if n != "title" { // which every entry has
			keys = append(keys, `"`+n+`"`)
		}
	}
	settings := `"epic":{"fields":[` + strings.Join(fields, ",") + `],"markers":[{"label":"bug","marker":"B"},{"label":"help","marker":"H"},{"label":"phase","marker":"P"}]},
		"collections":[{"dir":"debt","type":"debt","keys":["id","title","type","status",` + strings.Join(keys, ",") + `]}]`
	dir := trackerWith(t, settings)
	_, d, all := newStore(t)
	if _, err := d.Import("ODD", dir, "", everything, nil); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{"whoami"}, {"list", "--project", "ODD"}, {"add", "--help"}, {"add", "--project", "ODD", "--help"}, {"edit", "--help"}, {"new", "--project", "ODD", "--help"},
		{"epic", "new", "--project", "ODD", "--title", "E"},
		{"add", "--project", "ODD", "--epic", "ODD-1", "--title", "real", "--phase", "2", "--field", "title=odd", "--field", "component=c", "--label", "help"},
		{"edit", "ODD-2", "--field", "project=p", "--field", "no_blocker=n", "--component", "api"},
		{"new", "debt", "--project", "ODD", "--title", "entry", "--body", "Why.", "--phase", "3", "--field", "project=p", "--field", "body=b"},
	} {
		if out, err := served1(t, all, args...); err != nil {
			t.Fatalf("%v: %v %s", args, err, out)
		}
	}
	x, _, err := all.Index("ODD")
	if err != nil {
		t.Fatal(err)
	}
	it, _ := x.Get("ODD-2")
	if want := "map[component:c no_blocker:n phase:2 project:p title:odd]"; it.Title != "real" || it.Component != "api" || fmt.Sprint(it.Fields) != want || !it.HasLabel("help") {
		t.Errorf("%+v", it)
	}
	if it, _ := x.Get("ODD-3"); fmt.Sprint(it.Fields) != "map[body:b phase:3 project:p]" {
		t.Errorf("%+v", it)
	}

	// In a repository, component and project are free, and stay flags.
	in := func(args ...string) string {
		t.Helper()
		root := &cobra.Command{Use: "taskroll", SilenceUsage: true, SilenceErrors: true}
		root.AddCommand(Commands(Hooks{})...)
		var buf bytes.Buffer
		root.SetOut(&buf)
		root.SetErr(&buf)
		root.SetArgs(args)
		if err := root.Execute(); err != nil {
			t.Fatalf("%v: %v %s", args, err, buf.String())
		}
		return buf.String()
	}
	repo := t.TempDir()
	if err := os.MkdirAll(filepath.Join(repo, "docs"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(dir, filepath.Join(repo, "docs", "tasks")); err != nil {
		t.Fatal(err)
	}
	t.Chdir(repo)
	in("epic", "new", "--slug", "e", "--title", "E")
	in("add", "--epic", "epic-0-e", "--id", "PAY-001", "--title", "real", "--component", "c", "--project", "p")
	if out := in("edit", "pay-001", "--component", "d", "--project", "q"); !strings.HasPrefix(out, "updated PAY-001\n") {
		t.Errorf("only the case differs: %s", out)
	}
	if out := in("show", "PAY-001"); !strings.Contains(out, "component:  d") || !strings.Contains(out, "project:    q") {
		t.Error(out)
	}
	in("new", "debt", "--title", "x", "--body", "Why.", "--project", "p", "--field", "body=b")
}

// A command that panics is an error like any other, and is in the log.
func TestServedPanicIsAnError(t *testing.T) {
	_, d, _ := newStore(t)
	v := d.For("7", func(string, string) bool { panic("boom") })
	for args, write := range map[string]bool{"list": false, "archive": true} {
		ran, err := runServed(v, "ana", web.CommandRequest{Args: []string{args}, Project: "SHOP"})
		if err == nil || strings.Contains(err.Error(), "boom") || ran.Write != write {
			t.Errorf("%s: %+v %v", args, ran, err)
		}
	}
	// Nothing is left locked.
	if err := d.For("", everything).NewProject("API", "Interfaces"); err != nil {
		t.Error(err)
	}
}

func TestServedInAnyCase(t *testing.T) {
	_, _, all := newStore(t)
	for _, c := range []struct {
		says string
		args []string
	}{
		{"created SHOP-1", []string{"epic", "new", "--title", "E"}},
		{"SHOP-2", []string{"add", "--epic", "shop-1", "--title", "one"}},
		{"Depends: SHOP-2 (Later)", []string{"add", "--project", "Shop", "--epic", "shop-1", "--title", "two", "--depends", "shop-2 (Later)"}},
		{"1 item(s)", []string{"list", "--project", "shop", "--epic", "shop-1", "--depends-on", "shop-2"}},
		{"2 item(s)", []string{"list", "--project", "ALL"}},
		{"2 item(s)", []string{"list", "--project=All"}},
		{"created PAYMENTS, Payments", []string{"project", "new", "payments", "--name", "Payments"}},
		{"PAYMENTS is now called Paying", []string{"project", "rename", "Payments", "--name", "Paying"}},
		{"updated SHOP-2", []string{"edit", "shop-2", "--project", "shop", "--title", "uno"}},
		{"updated SHOP-2", []string{"edit", "shop-2", "--title", "eins"}},
	} {
		if out, err := served1(t, all, c.args...); err != nil || !strings.Contains(out, c.says) {
			t.Errorf("%v: %q %v", c.args, out, err)
		}
	}
}

func TestServedBurndownIsBounded(t *testing.T) {
	_, _, all := newStore(t)
	for _, args := range [][]string{{"epic", "new", "--title", "E"}, {"add", "--epic", "SHOP-1", "--title", "x"}, {"status", "SHOP-2", "done", "--on", "0001-02-01"}} {
		if _, err := served1(t, all, args...); err != nil {
			t.Fatal(err)
		}
	}
	if out, err := served1(t, all, "burndown", "--group-by", "week"); err == nil || !strings.Contains(err.Error(), "narrow it with --since") {
		t.Errorf("%d bytes, %v", len(out), err)
	}
	if out, err := served1(t, all, "burndown", "--group-by", "week", "--since", "2026-01-01"); err != nil {
		t.Errorf("%s %v", out, err)
	}
}

func TestServerSettingsAndExportCommands(t *testing.T) {
	data, _, all := newStore(t)
	if err := all.NewProject("API", "Interfaces"); err != nil {
		t.Fatal(err)
	}
	run := func(args ...string) (string, error) {
		cmd := serverCmd()
		cmd.SilenceUsage, cmd.SilenceErrors = true, true
		var buf bytes.Buffer
		cmd.SetOut(&buf)
		cmd.SetErr(&buf)
		cmd.SetArgs(append(args, "--data", data))
		err := cmd.Execute()
		return buf.String(), err
	}
	raw, err := run("settings", "shop")
	if err != nil || !json.Valid([]byte(raw)) || !strings.Contains(raw, `"name": "Web shop"`) {
		t.Fatalf("%s %v", raw, err)
	}
	file := filepath.Join(t.TempDir(), "shop.json")
	if err := os.WriteFile(file, []byte(strings.Replace(raw, `"legend": ""`, `"legend": "S is a day."`, 1)), 0o644); err != nil {
		t.Fatal(err)
	}
	if out, err := run("settings", "shop", file); err != nil || out != "replaced the settings of SHOP\n" {
		t.Errorf("%s %v", out, err)
	}
	if p, err := all.Project("SHOP"); err != nil || p.Settings.Epic.Legend != "S is a day." {
		t.Errorf("%+v %v", p, err)
	}
	if _, err := run("settings", "api", file); err == nil || !strings.Contains(err.Error(), "the key of API does not change") {
		t.Errorf("%v", err)
	}
	dir := filepath.Join(t.TempDir(), "all")
	if out, err := run("export", "--all", dir); err != nil || !strings.Contains(out, "2 project(s)") || !strings.Contains(out, "API, SHOP") {
		t.Errorf("%s %v", out, err)
	}
	for _, key := range []string{"API", "SHOP"} {
		if _, err := os.Stat(filepath.Join(dir, key, "taskroll.json")); err != nil {
			t.Error(err)
		}
	}
	for _, args := range [][]string{{"export", "--all", "SHOP", dir}, {"export", "SHOP"}} {
		if _, err := run(args...); err == nil {
			t.Errorf("%v worked", args)
		}
	}
	if out, err := run("export", "shop", filepath.Join(t.TempDir(), "x")); err != nil || !strings.Contains(out, "exported SHOP") {
		t.Errorf("%s %v", out, err)
	}
}

// What is archived is gone for good, which is not the server's failure; and
// a text a command can give, the board can change.
func TestArchivedAndLongOverHTTP(t *testing.T) {
	at, browser, csrf, _, all := deniedServer(t, t.TempDir())
	write := map[string]string{"X-Taskroll-Token": csrf, "Origin": at}
	p, err := all.Project("SHOP")
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"SHOP-2", "SHOP-3"} {
		if _, err := p.Store("ana").SetStatus(id, "done", ""); err != nil {
			t.Fatal(err)
		}
	}
	if res, err := p.Archive("v1", time.Now()); err != nil || res.Epics != 1 {
		t.Fatalf("%+v %v", res, err)
	}
	for _, id := range []string{"SHOP-1", "shop-2"} {
		if status, body := call(t, browser, http.MethodGet, at+"/api/items/"+id, "", nil); status != http.StatusGone || !strings.Contains(body, strings.ToUpper(id)+" is archived") {
			t.Errorf("%s: %d %s", id, status, body)
		}
	}
	if status, body := call(t, browser, http.MethodPost, at+"/api/items/SHOP-2/comments", `{"body":"x"}`, write); status != http.StatusGone {
		t.Errorf("a comment: %d %s", status, body)
	}

	epic, err := p.CreateEpic("ana", taskroll.NewEpic{Title: "E"})
	if err != nil {
		t.Fatal(err)
	}
	long := strings.Repeat("y", 200<<10)
	it, err := p.AddTask("ana", taskroll.NewTask{Epic: epic, Title: "x", Description: long})
	if err != nil {
		t.Fatal(err)
	}
	if status, body := call(t, browser, http.MethodPost, at+"/api/items/"+it.ID+"/edit", `{"description":{"from":"`+long+`","to":"`+long+`z"}}`, write); status != http.StatusOK {
		t.Errorf("a long description: %d %.100s", status, body)
	}
	if status, _ := call(t, browser, http.MethodPost, at+"/api/projects", `{"key":"API","name":"`+strings.Repeat("x", 70<<10)+`"}`, write); status != http.StatusBadRequest {
		t.Errorf("a long name: %d", status)
	}
	if status, body := call(t, browser, http.MethodGet, at+"/api/meta?project=ALL", "", nil); status != http.StatusOK || strings.Contains(body, `"name":"Web shop","project"`) {
		t.Errorf("%d %s", status, body)
	}
	if status, body := call(t, browser, http.MethodPost, at+"/api/items/"+it.ID+"/edit", `{"epic":{"from":"`+strings.ToLower(epic)+`","to":"`+epic+`"}}`, write); status != 422 || !strings.Contains(body, "already in") {
		t.Errorf("an epic in lower case: %d %s", status, body)
	}
}

// What a server says of itself cannot drive the terminal.
func TestStatusLineIsCleaned(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			_, _ = http.ReadRequest(bufio.NewReader(c))
			_, _ = c.Write([]byte("HTTP/1.1 500 \x1b]0;owned\x07\r\nContent-Length: 1\r\nConnection: close\r\n\r\nx"))
			_ = c.Close()
		}
	}()
	at := "http://" + ln.Addr().String()
	_, e1 := exchange(context.Background(), at, "c", "v")
	_, e2 := send(context.Background(), at, "t", web.CommandRequest{Args: []string{"whoami"}})
	for _, err := range []error{e1, e2} {
		if err == nil || !strings.Contains(err.Error(), "owned") || strings.ContainsAny(err.Error(), "\x1b\x07") {
			t.Errorf("%q", err)
		}
	}
}
