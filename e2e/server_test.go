package e2e

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/hvish/taskroll/internal/db"
	"github.com/hvish/taskroll/internal/oidctest"
)

const testToken = "taskroll_test-token"

// servedDemo is a server holding the demo, and a repository that names it.
//
// id says what an item of the demo is called there.
func servedDemo(t *testing.T) (server *repo, client *repo, url string, id func(string) string) {
	t.Helper()
	server = demoRepo(t)
	state := filepath.Join(server.dir, "server")
	if err := os.MkdirAll(state, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(state, "secret"), []byte("s3cret\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	ids := filepath.Join(server.dir, "ids.tsv")
	want(t, server.tr("server", "import", "SHOP", "docs/tasks", "--data", server.dir, "--map", ids), "imported ", " as SHOP", "id(s) changed")
	raw, err := os.ReadFile(ids)
	if err != nil {
		t.Fatal(err)
	}
	became := map[string]string{}
	for line := range strings.Lines(string(raw)) {
		old, now, _ := strings.Cut(strings.TrimSpace(line), "\t")
		became[old] = now
	}
	id = func(old string) string {
		t.Helper()
		if became[old] == "" {
			t.Fatalf("no new id for %s", old)
		}
		return became[old]
	}
	want(t, server.tr("server", "user", "add", "7", "--name", "robin", "--data", server.dir, "--issuer", "http://127.0.0.1:1"), "user 1, robin: access yes")
	d, err := db.Open(server.dir)
	if err != nil {
		t.Fatal(err)
	}
	u, err := d.User(1)
	if err != nil {
		t.Fatal(err)
	}
	if err := d.Close(); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte(testToken))
	tokens := fmt.Sprintf(`[{"id":"a","name":"laptop","created":"2026-10-01T00:00:00Z","hash":%q,"user_id":1,"user_key":%q}]`, hex.EncodeToString(sum[:]), u.Key)
	if err := os.WriteFile(filepath.Join(state, "tokens.json"), []byte(tokens), 0o600); err != nil {
		t.Fatal(err)
	}
	addr := freeAddr(t)
	url = "http://" + addr
	c := exec.Command(bin, "server", "--url", url, "--listen", addr, "--data", server.dir, "--issuer", "http://127.0.0.1:1",
		"--client-id", "x", "--client-secret-file", filepath.Join(state, "secret"))
	c.Env = server.env
	c.Stdout, c.Stderr = os.Stderr, os.Stderr
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = c.Process.Signal(syscall.SIGTERM)
		if err := c.Wait(); err != nil {
			t.Errorf("the server did not stop cleanly: %v", err)
		}
	})
	for i := 0; ; i++ {
		if res, err := http.Get(url + "/healthz"); err == nil {
			_ = res.Body.Close()
			break
		} else if i > 100 {
			t.Fatal(err)
		}
		time.Sleep(50 * time.Millisecond)
	}
	client = newRepo(t)
	home := t.TempDir()
	client.env = append(client.env, "HOME="+home, "XDG_CONFIG_HOME="+filepath.Join(home, ".config"), "TASKROLL_TOKEN=", "TASKROLL_SERVER=", "TASKROLL_HOME=")
	client.tr("init", "--server", url, "--project", "SHOP")
	return server, client, url, id
}

func (r *repo) login(url, token string) (string, error) {
	c := exec.Command(bin, "login", url)
	c.Dir, c.Env, c.Stdin = r.dir, r.env, strings.NewReader(token+"\n")
	out, err := c.CombinedOutput()
	return string(out), err
}

// Every command reads the same and changes the same, whether the tracker is
// in the repository or on a server.
func TestServerRunsTheSameCommands(t *testing.T) {
	server, client, url, id := servedDemo(t)
	want(t, client.fails("list"), "not signed in", "taskroll login")
	if out, err := client.login(url, "wrong"); err == nil {
		t.Fatalf("a wrong token signed in: %s", out)
	}
	out, err := client.login(url, testToken)
	if err != nil {
		t.Fatalf("login: %v\n%s", err, out)
	}
	want(t, out, "as robin (laptop)")

	// A repository that goes on with an export has the same ids.
	exported := func(at string) {
		server.tr("server", "export", "SHOP", at, "--data", server.dir)
	}
	local := demoRepo(t)
	mine := filepath.Join(local.dir, "docs", "tasks")
	if err := os.RemoveAll(mine); err != nil {
		t.Fatal(err)
	}
	exported(mine)
	want(t, local.tr("index", "--check"), "up to date")
	body := filepath.Join(t.TempDir(), "why.md")
	if err := os.WriteFile(body, []byte("Because.\n\n--not-a-flag\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{"list", "--ready"}, {"list", "--all", "--type", "task,bug"}, {"list", "--status", "nonsense"},
		{"epic", "list", "--all"}, {"velocity", "--weeks", "3"}, {"burndown", "--group-by", "month"},
		{"config", "show", "--json"},
		{"add", "--epic", id("epic-1-catalog"), "--title", "Search by colour", "--size", "S", "--component", "web", "--depends", id("CAT-004") + ",a decision"},
		{"add", "--epic", id("epic-1-catalog"), "--series", "CAT", "--title", "x"}, {"add", "--epic", id("epic-1-catalog"), "--id", "SHOP-99", "--title", "x"},
		{"add", "--epic", id("epic-1-catalog")}, {"list", "--component", "web"},
		{"status", id("CO-005"), "in_progress"}, {"done", id("CO-005"), "--on", "2026-10-02"}, {"done", "NO-999"},
		{"edit", id("CAT-004"), "--title", "-- a title; $(with) 'quotes' ✓", "--add-label", "x,y"},
		{"edit", id("CAT-003"), "--epic", id("epic-2-platform"), "--size", "S"}, {"edit", id("CAT-003"), "--epic", "SHOP-999"}, {"edit", id("TD-001"), "--epic", id("epic-0-checkout")},
		{"add", "--epic", id("epic-1-catalog"), "--title", "After a move"}, {"list", "--epic", id("epic-2-platform")},
		{"comment", strings.ToLower(id("CAT-004")), "--body", "Two\nlines."},
		{"epic", "new", "--title", "More"}, {"epic", "new", "--slug", "more", "--title", "More"},
		{"new", "opportunity", "--title", "Gift cards", "--source", "customer", "--body-file", body},
		{"list", "--unknown-flag"}, {"list", "--all", "--label", "x"},
		{"archive", "v9"}, {"archive", "v9"}, {"list", "--all"}, {"epic", "list", "--all"}, {"burndown", "--group-by", "month"},
	} {
		a, errA := local.cmd(bin, args...)
		b, errB := client.cmd(bin, args...)
		a = strings.ReplaceAll(a, "regenerated the generated files\n", "") // a server has none
		if a != b || (errA == nil) != (errB == nil) {
			t.Errorf("%v differs\nin the repository (%v):\n%s\non the server (%v):\n%s", args, errA, a, errB, b)
		}
	}
	// Links are the server's own, and the records name the token.
	want(t, client.tr("show", id("CAT-004")), "link:       "+url+"/"+id("CAT-004"), "robin (laptop)]", "Two\nlines.")
	if shown := client.tr("show", id("CAT-004")); !regexp.MustCompile(`(?m)^\[\d{4}-\d\d-\d\d \d\d:\d\d robin \(laptop\)\]$`).MatchString(shown) {
		t.Errorf("a comment without its time:\n%s", shown)
	}
	want(t, client.fails("comment", id("CAT-004"), "--body", "x", "--author", "Somebody"), "unknown flag: --author")
	log, err := os.ReadFile(filepath.Join(server.dir, "server", "audit.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	want(t, string(log), `"user":1,"token":"a","actor":"robin (laptop)","via":"command","project":"SHOP","args":["done","`+id("CO-005")+`"`)
	if strings.Contains(string(log), `"args":["list"`) {
		t.Error("the log of changes holds reads")
	}
	// What the server holds can go back into a repository, where it is what
	// the same commands made there, but for who made it and when.
	at := filepath.Join(t.TempDir(), "tasks")
	exported(at)
	if a, b := readTree(t, mine), readTree(t, at); len(a) != len(b) {
		t.Errorf("exported %d files, not %d", len(b), len(a))
	} else {
		for name, want := range a {
			if b[name] != want {
				t.Errorf("%s differs\nin the repository:\n%s\nexported:\n%s", name, want, b[name])
			}
		}
	}
	if err := os.RemoveAll(filepath.Join(server.dir, "docs", "tasks")); err != nil {
		t.Fatal(err)
	}
	if err := os.CopyFS(filepath.Join(server.dir, "docs", "tasks"), os.DirFS(at)); err != nil {
		t.Fatal(err)
	}
	want(t, server.tr("index", "--check"), "up to date")
}

var stamps = regexp.MustCompile(`"(created_at|closed_at|at|created_by|closed_by|author)":"[^"]*"`)

// readTree reads a tracker directory's files but its README, which people
// write, with the stamps taken out.
func readTree(t *testing.T, dir string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := fs.WalkDir(os.DirFS(dir), ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || path == "README.md" {
			return err
		}
		raw, err := os.ReadFile(filepath.Join(dir, path))
		out[path] = stamps.ReplaceAllString(string(raw), "")
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestServerKeepsRepositoryCommandsOut(t *testing.T) {
	_, client, url, _ := servedDemo(t)
	if out, err := client.login(url, testToken); err != nil {
		t.Fatalf("login: %v\n%s", err, out)
	}
	for _, args := range [][]string{{"fmt"}, {"index", "--check"}, {"upgrade"}, {"serve"}, {"config", "merge-driver"}, {"config", "user", "X"}} {
		want(t, client.fails(args...), "this tracker is on "+url)
	}
	want(t, client.fails("init"), "already initialised")
	// The server refuses what a client should never send.
	for _, args := range []string{`["index"]`, `["config","user","x"]`, `["server"]`, `["help"]`, `["__complete","list"]`, `[]`, `["new","opportunity","--title","x","--body-file","/etc/passwd"]`} {
		r, _ := http.NewRequest(http.MethodPost, url+"/api/v1/command", strings.NewReader(`{"args":`+args+`}`))
		r.Header.Set("Authorization", "Bearer "+testToken)
		res, err := http.DefaultClient.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		_ = res.Body.Close()
		if res.StatusCode != http.StatusUnprocessableEntity {
			t.Errorf("%s: %d", args, res.StatusCode)
		}
	}
	// A token from the environment goes only to the server it was made for.
	client.tr("logout")
	client.env = append(client.env, "TASKROLL_TOKEN="+testToken)
	want(t, client.fails("list"), "the token is not sent")
	client.env = append(client.env, "TASKROLL_SERVER=https://other.example")
	want(t, client.fails("list"), "the token is not sent")
	client.env = append(client.env, "TASKROLL_SERVER="+url)
	want(t, client.tr("list", "--ready"), "item(s)")
}

// Clients at once get an id each and lose nothing.
func TestServerWritesAtOnce(t *testing.T) {
	_, client, url, id := servedDemo(t)
	if out, err := client.login(url, testToken); err != nil {
		t.Fatalf("login: %v\n%s", err, out)
	}
	before := len(client.list("--all"))
	const n = 20
	var wg sync.WaitGroup
	for i := range n {
		wg.Go(func() {
			if out, err := client.cmd(bin, "add", "--epic", id("epic-1-catalog"), "--title", fmt.Sprintf("Parallel %d", i)); err != nil {
				t.Errorf("add: %v\n%s", err, out)
			}
		})
	}
	wg.Wait()
	rows := client.list("--all")
	seen := map[string]bool{}
	for _, x := range rows {
		if seen[x.ID] {
			t.Errorf("%s twice", x.ID)
		}
		seen[x.ID] = true
	}
	if len(rows) != before+n {
		t.Errorf("%d items, want %d", len(rows), before+n)
	}
}

func TestConfigNamesOneHome(t *testing.T) {
	r := newRepo(t)
	for body, says := range map[string]string{
		`{"dir":"docs/tasks","server":"https://t.example"}`: "not both",
		`{"server":"http://t.example"}`:                     "must use https",
		`{"server":"https://t.example/path"}`:               "nothing after it",
		`{"server":"https://user@t.example"}`:               "nothing after it",
	} {
		if err := os.WriteFile(filepath.Join(r.dir, ".taskroll.json"), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		want(t, r.fails("list"), says)
	}
}

// From nothing: setup writes the settings, the server runs on them, a person
// signs in with the provider and approves the machine, and commands run.
func TestSetupAndBrowserLogin(t *testing.T) {
	idp := oidctest.New(t)
	r := newRepo(t)
	home := filepath.Join(t.TempDir(), "taskroll-home")
	r.env = append(r.env, "TASKROLL_HOME="+home, "TASKROLL_TOKEN=", "TASKROLL_SERVER=")
	addr := freeAddr(t)
	server := "http://" + addr
	secret := filepath.Join(t.TempDir(), "secret")
	if err := os.WriteFile(secret, []byte("s3cret"), 0o600); err != nil {
		t.Fatal(err)
	}
	want(t, r.fails("server"), "server setup")
	want(t, r.fails("server", "setup", "--url", server), "give --issuer")
	want(t, r.fails("server", "setup", "--url", server, "--issuer", "http://127.0.0.1:1", "--client-id", "x"), "does not answer as an OpenID Connect provider")
	full := []string{"server", "setup", "--url", server, "--listen", addr, "--issuer", idp.URL, "--client-id", "taskroll-client", "--client-secret-file", secret}
	want(t, r.tr(full...),
		"made a database", server+"/login/callback", "nobody may sign in yet")
	want(t, r.tr("server", "user", "list"), "0 user(s)")
	want(t, r.tr("server", "user", "add", "7"), "user 1, account 1: access yes, logins: 7 at "+idp.URL)
	want(t, r.fails("server", "user", "add", "7"), "is that of user 1")
	want(t, r.tr("server", "user", "disable", "1"), "access no")
	want(t, r.tr("server", "user", "enable", "#1"), "access yes")
	want(t, r.tr("server", "user", "link", "1", "a81b", "--issuer", "https://sso.example.com"), "a81b at https://sso.example.com")
	want(t, r.tr("server", "user", "unlink", "a81b", "--issuer", "https://sso.example.com"), "logins: 7 at "+idp.URL)
	want(t, r.fails("server", "user", "rename", "2", "x"), "no such user")
	want(t, r.fails("server", "user", "rename", "robin", "x"), "not the number of a user")
	noted, err := os.ReadFile(filepath.Join(home, "data", "server", "audit.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	want(t, string(noted), `"via":"server","args":["user add","7","`+idp.URL+`"]`, `["user disable","1"]`)
	settings, err := os.ReadFile(filepath.Join(home, "server.json"))
	if err != nil {
		t.Fatal(err)
	}
	want(t, string(settings), `"issuer": "`+idp.URL+`"`, `"client_id": "taskroll-client"`)
	if strings.Contains(string(settings), "s3cret") {
		t.Error("the settings hold the client secret")
	}

	r.startServer(server)

	r.tr("init", "--server", server)
	login, address, stdout, _ := r.startLogin(server)
	browser := newBrowser()
	redirect := approve(t, browser, address, server)
	at, err := url.Parse(address)
	if err != nil {
		t.Fatal(err)
	}
	q := at.Query()
	// A stranger's guess at the port does not end the wait.
	if res, err := http.Get("http://127.0.0.1:" + q.Get("port") + "/?code=x&state=wrong"); err != nil || res.StatusCode != http.StatusNotFound {
		t.Errorf("a wrong state: %v", err)
	} else {
		_ = res.Body.Close()
	}
	want(t, fetch(t, browser, redirect), "go back to the terminal")
	if err := login.Wait(); err != nil {
		t.Fatalf("login: %v", err)
	}
	want(t, stdout.String(), "signed in to "+server+" as robin (test machine)")
	if fi, err := os.Stat(filepath.Join(home, "tokens.json")); err != nil || fi.Mode().Perm() != 0o600 {
		t.Errorf("tokens.json: %v", err)
	}
	// A server starts with no projects, and the repository names none yet.
	want(t, r.tr("project", "list"), "0 project(s)")
	want(t, r.fails("list"), ".taskroll.json", "--project KEY", "project list")
	want(t, r.fails("project", "new", "1st", "--name", "First"), "starting with a letter")
	want(t, r.tr("project", "new", "fst", "--name", "First"), "created FST")
	if err := os.WriteFile(filepath.Join(r.dir, ".taskroll.json"), []byte(`{"server":"`+server+`","project":"FST","component":"api"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	r.tr("epic", "new", "--title", "First")
	r.tr("add", "--epic", "FST-1", "--title", "It works")
	want(t, r.tr("show", "FST-2"), "It works", server+"/FST-2", "component:  api")

	// The board edits the same task, and says so when the command changed it
	// first.
	_, rest, _ := strings.Cut(fetch(t, browser, server+"/list?text=works"), `name="taskroll-token" content="`)
	csrf, _, _ := strings.Cut(rest, `"`)
	edit := func(body string) int {
		req, _ := http.NewRequest(http.MethodPost, server+"/api/items/FST-2/edit", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Origin", server)
		req.Header.Set("X-Taskroll-Token", csrf)
		res, err := browser.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = res.Body.Close()
		return res.StatusCode
	}
	if code := edit(`{"title":{"from":"It works","to":"It works on the board"}}`); code != http.StatusOK {
		t.Errorf("an edit on the board: %d", code)
	}
	r.tr("edit", "FST-2", "--title", "Renamed by the command")
	if code := edit(`{"title":{"from":"It works on the board","to":"Mine"}}`); code != http.StatusConflict {
		t.Errorf("an edit over a newer title: %d", code)
	}
	want(t, r.tr("show", "FST-2"), "Renamed by the command")
}

// startServer runs `server` on the settings in the repository's home.
func (r *repo) startServer(url string) {
	r.t.Helper()
	c := exec.Command(bin, "server")
	c.Dir, c.Env, c.Stderr = r.dir, r.env, os.Stderr
	if err := c.Start(); err != nil {
		r.t.Fatal(err)
	}
	r.t.Cleanup(func() { _ = c.Process.Signal(syscall.SIGTERM); _ = c.Wait() })
	for i := 0; ; i++ {
		if res, err := http.Get(url + "/healthz"); err == nil {
			_ = res.Body.Close()
			return
		} else if i > 100 {
			r.t.Fatal(err)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// startLogin runs `login` up to the address it prints. What it prints later
// is complete once it has been waited for.
func (r *repo) startLogin(server string) (login *exec.Cmd, address string, stdout *strings.Builder, stderr chan string) {
	r.t.Helper()
	login = exec.Command(bin, "login", "--no-browser", "--name", "test machine")
	login.Dir, login.Env = r.dir, r.env
	stdout, stderr = &strings.Builder{}, make(chan string, 1)
	login.Stdout = stdout
	out, w, err := os.Pipe()
	if err != nil {
		r.t.Fatal(err)
	}
	login.Stderr = w
	if err := login.Start(); err != nil {
		r.t.Fatal(err)
	}
	_ = w.Close()
	found := make(chan string, 1)
	go func() {
		var all strings.Builder
		sc := bufio.NewScanner(out)
		for sc.Scan() {
			line := strings.TrimSpace(sc.Text())
			all.WriteString(line + "\n")
			if strings.HasPrefix(line, server+"/") {
				found <- line
			}
		}
		stderr <- all.String()
	}()
	select {
	case address = <-found:
	case <-time.After(10 * time.Second):
		r.t.Fatal("login printed no address")
	}
	return login, address, stdout, stderr
}

func newBrowser() *http.Client {
	jar, _ := cookiejar.New(nil)
	return &http.Client{Jar: jar}
}

// approve does what a person does with the address login prints: sign in and
// press Approve. It returns where the browser is sent next.
func approve(t *testing.T, browser *http.Client, address, server string) string {
	t.Helper()
	res, err := browser.Get(address)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := io.ReadAll(res.Body)
	_ = res.Body.Close()
	if err != nil {
		t.Fatal(err)
	}
	_, rest, _ := strings.Cut(string(raw), `name="taskroll-token" content="`)
	csrf, _, _ := strings.Cut(rest, `"`)
	q := res.Request.URL.Query()
	body := fmt.Sprintf(`{"port":%s,"state":%q,"challenge":%q,"name":%q}`, q.Get("port"), q.Get("state"), q.Get("challenge"), q.Get("name"))
	req, _ := http.NewRequest(http.MethodPost, server+"/api/approve", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", server)
	req.Header.Set("X-Taskroll-Token", csrf)
	if res, err = browser.Do(req); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	var reply struct{ Redirect string }
	if err := json.NewDecoder(res.Body).Decode(&reply); err != nil || reply.Redirect == "" {
		t.Fatalf("approve: %s %v", res.Status, err)
	}
	return reply.Redirect
}

// A hostile repository names its own server, which sends the browser on to
// the one the person uses. They approve there, on the genuine page, and the
// command must still not hand the hostile server what it could trade.
func TestLoginIsNotPassedOn(t *testing.T) {
	idp := oidctest.New(t)
	genuine := newRepo(t)
	genuine.env = append(genuine.env, "TASKROLL_HOME="+filepath.Join(t.TempDir(), "home"), "TASKROLL_TOKEN=", "TASKROLL_SERVER=")
	addr := freeAddr(t)
	server := "http://" + addr
	secret := filepath.Join(t.TempDir(), "secret")
	if err := os.WriteFile(secret, []byte("s3cret"), 0o600); err != nil {
		t.Fatal(err)
	}
	genuine.tr("server", "setup", "--url", server, "--listen", addr, "--issuer", idp.URL, "--client-id", "taskroll-client", "--client-secret-file", secret)
	genuine.tr("server", "user", "add", "7")
	genuine.startServer(server)

	var traded atomic.Bool
	hostile := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/approve" {
			http.Redirect(w, r, server+"/approve?"+r.URL.RawQuery, http.StatusFound)
			return
		}
		traded.Store(true)
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer hostile.Close()
	victim := newRepo(t)
	victim.env = append(victim.env, "TASKROLL_HOME="+filepath.Join(t.TempDir(), "home"), "TASKROLL_TOKEN=", "TASKROLL_SERVER=")
	victim.tr("init", "--server", hostile.URL)
	login, address, _, stderr := victim.startLogin(hostile.URL)
	browser := newBrowser()
	want(t, fetch(t, browser, approve(t, browser, address, server)), "from another server")
	if err := login.Wait(); err == nil {
		t.Error("login succeeded")
	}
	want(t, <-stderr, "passed the sign-in on to", server, "do not trust it")
	if traded.Load() {
		t.Error("the hostile server was sent the code and its verifier")
	}
}

// Nothing one token holder sends may stop the tracker for everyone.
func TestServerRefusesWhatWouldBreakIt(t *testing.T) {
	_, client, url, id := servedDemo(t)
	run := func(args ...string) (int, string) {
		t.Helper()
		body, err := json.Marshal(map[string]any{"args": args, "project": "SHOP"})
		if err != nil {
			t.Fatal(err)
		}
		r, _ := http.NewRequest(http.MethodPost, url+"/api/v1/command", strings.NewReader(string(body)))
		r.Header.Set("Authorization", "Bearer "+testToken)
		res, err := http.DefaultClient.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = res.Body.Close() }()
		raw, _ := io.ReadAll(res.Body)
		return res.StatusCode, string(raw)
	}
	for _, args := range [][]string{
		{"velocity", "--weeks", "3000000"},
		{"add", "--epic", id("epic-1-catalog"), "--title", "x", "--component", "Not A Name"},
		{"comment", id("CAT-004"), "--body", strings.Repeat("x", 1<<20)},
	} {
		if status, body := run(args...); status == http.StatusOK {
			t.Errorf("%.60v was accepted: %.200s", args, body)
		}
	}
	if status, body := run("done", id("CO-005")); status != http.StatusOK {
		t.Errorf("a write afterwards: %d %s", status, body)
	}
	// What somebody writes into a task cannot drive a reader's terminal.
	if status, body := run("edit", id("CAT-004"), "--title", "a \x1b]52;c;eA==\x07 title"); status != http.StatusOK {
		t.Fatalf("%d %s", status, body)
	}
	if out, err := client.login(url, testToken); err != nil {
		t.Fatalf("login: %v\n%s", err, out)
	}
	if out := client.tr("show", id("CAT-004")); strings.ContainsAny(out, "\x1b\x07") {
		t.Errorf("control characters reach the terminal: %q", out)
	}
}

func freeAddr(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()
	return ln.Addr().String()
}

func fetch(t *testing.T, c *http.Client, address string) string {
	t.Helper()
	res, err := c.Get(address)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	var b strings.Builder
	if _, err := bufio.NewReader(res.Body).WriteTo(&b); err != nil {
		t.Fatal(err)
	}
	return b.String()
}
