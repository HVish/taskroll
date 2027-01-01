package cli

import (
	"cmp"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/hvish/taskroll"
	"github.com/hvish/taskroll/internal/db"
	"github.com/hvish/taskroll/internal/oidctest"
	"github.com/hvish/taskroll/internal/web"
)

const robinSub, kimSub = "sub-4711-r", "sub-4712-k"

// team is a server that two users may use, both signed in, with a project
// SHOP of an epic and two tasks. as sends a request of one of them.
type team struct {
	t     *testing.T
	at    string
	data  string
	idp   *oidctest.Provider
	store *db.DB
	who   map[string]*member
}

type member struct {
	browser     *http.Client
	csrf, token string
}

func newTeam(t *testing.T) *team {
	t.Helper()
	data, store, all := newStore(t)
	p, err := all.Project("SHOP")
	if err != nil {
		t.Fatal(err)
	}
	epic, err := p.CreateEpic("ana", taskroll.NewEpic{Title: "Epic"})
	if err != nil {
		t.Fatal(err)
	}
	for _, title := range []string{"first", "second"} {
		if _, err := p.AddTask("ana", taskroll.NewTask{Epic: epic, Title: title}); err != nil {
			t.Fatal(err)
		}
	}
	tm := &team{t: t, data: data, idp: oidctest.New(t), store: store, who: map[string]*member{}}
	srv := httptest.NewUnstartedServer(nil)
	tm.at = "http://" + srv.Listener.Addr().String()
	cfg := hostedConfig(store, tm.at, everything)
	cfg.Issuer, cfg.ClientID, cfg.ClientSecret = tm.idp.URL, "taskroll-client", "s3cret"
	cfg.State = stateDir(data)
	h, err := web.NewHosted(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(h.Close)
	srv.Config.Handler = h.Handler()
	srv.Start()
	t.Cleanup(srv.Close)
	for _, sub := range []string{robinSub, kimSub} {
		if _, err := store.AddUser(tm.login(sub), ""); err != nil {
			t.Fatal(err)
		}
	}
	tm.signIn(robinSub, "robin", "")
	tm.signIn(kimSub, "kim@example.com", "Kim Berg")
	return tm
}

func (tm *team) login(sub string) db.Identity { return db.Identity{Issuer: tm.idp.URL, Subject: sub} }

func (tm *team) rename(id int, name string) {
	tm.t.Helper()
	if _, err := tm.store.Rename(id, name); err != nil {
		tm.t.Fatal(err)
	}
}

func (tm *team) signIn(sub, username, name string) {
	tm.t.Helper()
	tm.idp.Subject = sub
	tm.idp.Tamper = func(c map[string]any) {
		c["preferred_username"], c["name"], c["email"] = username, name, sub+"@example.com"
	}
	jar, _ := cookiejar.New(nil)
	m := &member{browser: &http.Client{Jar: jar}}
	status, page := call(tm.t, m.browser, http.MethodGet, tm.at+"/", "", nil)
	_, rest, _ := strings.Cut(page, `name="taskroll-token" content="`)
	m.csrf, _, _ = strings.Cut(rest, `"`)
	if status != http.StatusOK || m.csrf == "" {
		tm.t.Fatalf("%s: %d %s", sub, status, page)
	}
	tm.who[sub] = m
	var made struct{ Token string }
	if err := json.Unmarshal([]byte(tm.post(sub, "/api/tokens", `{"name":"`+strings.Trim(strings.Fields(cmp.Or(name, username))[0], ",")+`"}`, http.StatusOK)), &made); err != nil {
		tm.t.Fatal(err)
	}
	m.token = made.Token
}

func (tm *team) post(sub, path, body string, want int) string {
	tm.t.Helper()
	m := tm.who[sub]
	status, got := call(tm.t, m.browser, http.MethodPost, tm.at+path, body, map[string]string{"X-Taskroll-Token": m.csrf, "Origin": tm.at})
	if status != want {
		tm.t.Errorf("%s %s: %d %s", path, body, status, got)
	}
	return got
}

func (tm *team) get(sub, path string, into any) string {
	tm.t.Helper()
	status, got := call(tm.t, tm.who[sub].browser, http.MethodGet, tm.at+path, "", nil)
	if err := json.Unmarshal([]byte(got), into); err != nil || status != http.StatusOK {
		tm.t.Errorf("%s: %d %s", path, status, got)
	}
	return got
}

func (tm *team) run(sub string, want int, args ...string) string {
	tm.t.Helper()
	body, _ := json.Marshal(web.CommandRequest{Args: args, Project: "SHOP"})
	status, got := call(tm.t, http.DefaultClient, http.MethodPost, tm.at+web.CommandPath, string(body), map[string]string{"Authorization": "Bearer " + tm.who[sub].token})
	var reply web.CommandReply
	if err := json.Unmarshal([]byte(got), &reply); err != nil || status != want {
		tm.t.Errorf("%v: %d %s", args, status, got)
	}
	return reply.Output + reply.Error
}

type assigned struct {
	ID       string      `json:"id"`
	Assignee *web.Person `json:"assignee"`
}

func ids(rows []assigned) string {
	var out []string
	for _, r := range rows {
		out = append(out, r.ID)
	}
	return strings.Join(out, " ")
}

func TestAssignOverHTTP(t *testing.T) {
	tm := newTeam(t)
	var seen strings.Builder // everything that was answered
	var meta struct {
		People []web.Person
		Me     string
		Actor  string
	}
	for _, at := range []string{"/api/meta", "/api/meta?project=SHOP"} {
		seen.WriteString(tm.get(kimSub, at, &meta))
		// A user name that is an e-mail address gives way to the name.
		if want := []web.Person{{ID: "#2", Name: "Kim Berg"}, {ID: "#1", Name: "robin"}}; !slices.Equal(meta.People, want) || meta.Me != "#2" || meta.Actor != "Kim Berg" {
			t.Errorf("%+v", meta)
		}
	}
	if status, _ := call(t, http.DefaultClient, http.MethodGet, tm.at+"/api/meta", "", nil); status != http.StatusUnauthorized {
		t.Errorf("a stranger: %d", status)
	}

	edit := "/api/items/SHOP-2/edit"
	robin := `{"assignee":{"from":"","to":"#1"}}`
	m := tm.who[kimSub]
	for name, h := range map[string]map[string]string{"no token": {"Origin": tm.at}, "another origin": {"Origin": "https://evil.example", "X-Taskroll-Token": m.csrf}} {
		if status, _ := call(t, m.browser, http.MethodPost, tm.at+edit, robin, h); status != http.StatusForbidden {
			t.Errorf("%s: %d", name, status)
		}
	}
	var row assigned
	got := tm.post(kimSub, edit, robin, http.StatusOK)
	seen.WriteString(got)
	if err := json.Unmarshal([]byte(got), &row); err != nil || row.Assignee == nil || *row.Assignee != (web.Person{ID: "#1", Name: "robin"}) {
		t.Errorf("%s", got)
	}
	// Somebody else chose first.
	if got := tm.post(kimSub, edit, `{"assignee":{"from":"","to":"#2"}}`, http.StatusConflict); !strings.Contains(got, `"item"`) {
		t.Error(got)
	}
	for _, to := range []string{"#3", "#0", "#99999999999", robinSub, "sub"} {
		tm.post(kimSub, edit, `{"assignee":{"from":"#1","to":"`+to+`"}}`, http.StatusUnprocessableEntity)
	}
	tm.post(kimSub, "/api/items/SHOP-1/edit", `{"assignee":{"from":"","to":"#1"}}`, http.StatusUnprocessableEntity)
	tm.post(kimSub, "/api/tasks", `{"project":"SHOP","epic":"SHOP-1","title":"x","assignee":"#7"}`, http.StatusUnprocessableEntity)
	seen.WriteString(tm.post(kimSub, "/api/tasks", `{"project":"SHOP","epic":"SHOP-1","title":"third","assignee":"#2"}`, http.StatusOK))

	for q, want := range map[string]string{"me": "SHOP-4", "none": "SHOP-3", "%231": "SHOP-2", "me,none": "SHOP-3 SHOP-4", "%2377": ""} {
		var rows []assigned
		seen.WriteString(tm.get(kimSub, "/api/items?assignee="+q, &rows))
		if ids(rows) != want {
			t.Errorf("%s: %s", q, ids(rows))
		}
	}
	var epic struct{ Children []assigned }
	seen.WriteString(tm.get(robinSub, "/api/items/SHOP-1", &epic))
	if len(epic.Children) != 3 || epic.Children[0].Assignee == nil || epic.Children[1].Assignee != nil {
		t.Errorf("%+v", epic)
	}

	// Another name, and it is the same person. The one the provider has does not
	// come back at the next sign-in.
	tm.post(robinSub, "/api/me", `{"name":"alex"}`, http.StatusOK)
	tm.signIn(robinSub, "robin", "Robin Hood")
	seen.WriteString(tm.get(kimSub, "/api/items/SHOP-2", &row))
	if row.Assignee.Name != "alex" || row.Assignee.ID != "#1" {
		t.Errorf("%+v", row.Assignee)
	}
	tm.post(kimSub, edit, `{"assignee":{"from":"#1","to":""}}`, http.StatusOK)

	for _, secret := range []string{"sub-47", "@example.com"} {
		if strings.Contains(seen.String(), secret) {
			t.Errorf("the board is told %s", secret)
		}
	}
	var log []string
	for _, e := range readLog(t, tm.data) {
		if e.Via == "board" && e.Error == "" && strings.Contains(strings.Join(e.Args, " "), "assignee") {
			log = append(log, e.Actor+": "+strings.Join(e.Args, " "))
		}
	}
	if want := []string{"Kim Berg: edit SHOP-2 --assignee=robin#1", "Kim Berg: add SHOP-4 --epic=SHOP-1 --title=third --assignee=Kim Berg#2", "Kim Berg: edit SHOP-2 --assignee=none"}; !slices.Equal(log, want) {
		t.Errorf("the log says %q", log)
	}
}

func TestAssignByCommand(t *testing.T) {
	tm := newTeam(t)
	var all strings.Builder
	says := func(got string, want ...string) {
		t.Helper()
		all.WriteString(got)
		for _, w := range want {
			if !strings.Contains(got, w) {
				t.Errorf("%q does not say %q", got, w)
			}
		}
	}
	says(tm.run(robinSub, 200, "edit", "SHOP-2", "--assignee", "me"))
	says(tm.run(kimSub, 200, "show", "SHOP-2"), "assignee", "robin")
	says(tm.run(kimSub, 200, "add", "--epic", "SHOP-1", "--title", "third", "--assignee", "kim berg"), "SHOP-4")
	says(tm.run(kimSub, 200, "list", "--assignee", "me"), "SHOP-4")
	says(tm.run(kimSub, 422, "edit", "SHOP-2", "--assignee", "kim"), "Kim Berg, robin", "or me, or none")
	says(tm.run(kimSub, 422, "list", "--assignee", "nobody"), "Kim Berg, robin")
	if got := tm.run(kimSub, 200, "list", "--assignee", "robin", "--json"); !strings.Contains(got, `"assignee": "robin"`) || strings.Contains(got, "SHOP-4") {
		t.Error(got)
	} else {
		all.WriteString(got)
	}
	if got := tm.run(kimSub, 200, "list", "--assignee", "none"); !strings.Contains(got, "SHOP-3") || strings.Contains(got, "SHOP-2") {
		t.Error(got)
	}
	tm.rename(2, "robin") // now there are two
	says(tm.run(robinSub, 422, "edit", "SHOP-3", "--assignee", "robin"), "robin#1, robin#2")
	says(tm.run(robinSub, 200, "edit", "SHOP-3", "--assignee", "robin#2"))
	says(tm.run(robinSub, 200, "show", "SHOP-3"), "robin#2")
	says(tm.run(robinSub, 200, "edit", "SHOP-3", "--assignee", "none"))
	if got := tm.run(robinSub, 200, "show", "SHOP-3"); strings.Contains(got, "assignee") {
		t.Error(got)
	}
	if strings.Contains(all.String(), "sub-47") || strings.Contains(all.String(), "@example") {
		t.Errorf("a command says who the provider says it is: %s", all.String())
	}
	var log []string
	for _, e := range readLog(t, tm.data) {
		if e.Via == "command" && e.Error == "" {
			log = append(log, strings.Join(e.Args, " "))
		}
	}
	if want := []string{"edit SHOP-2 --assignee me assignee=robin#1", "add --epic SHOP-1 --title third --assignee kim berg assignee=Kim Berg#2", "edit SHOP-3 --assignee robin#2 assignee=robin#2", "edit SHOP-3 --assignee none"}; !slices.Equal(log, want) {
		t.Errorf("the log says %q", log)
	}
}

// One who was stopped keeps the tasks, and everything that shows them says so.
func TestAssigneeWithoutAccess(t *testing.T) {
	tm := newTeam(t)
	if _, err := tm.store.AddUser(tm.login("sub-off"), "robin"); err != nil {
		t.Fatal(err)
	}
	me := "me"
	if err := tm.store.For(3, everything).On("SHOP-2", func(p *taskroll.Project, id string) error {
		_, err := p.Edit("ana", id, taskroll.Edit{Assignee: &me})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := tm.store.SetActive(3, false); err != nil {
		t.Fatal(err)
	}
	tm.run(kimSub, 200, "edit", "SHOP-3", "--assignee", "robin") // the other one, who has access
	gone := web.Person{ID: "#3", Name: "robin", Gone: true}
	var row assigned
	if got := tm.get(kimSub, "/api/items/SHOP-2", &row); row.Assignee == nil || *row.Assignee != gone {
		t.Error(got)
	}
	var meta struct{ People []web.Person }
	if got := tm.get(kimSub, "/api/meta?project=SHOP", &meta); !slices.Contains(meta.People, gone) {
		t.Error(got)
	}
	if got := tm.run(kimSub, 200, "show", "SHOP-2"); !strings.Contains(got, "robin (no access)") {
		t.Error(got)
	}
	if got := tm.run(kimSub, 200, "show", "SHOP-3"); strings.Contains(got, "no access") {
		t.Error(got)
	}
	var rows []struct {
		ID   string `json:"id"`
		Gone bool   `json:"assignee_gone"`
	}
	if err := json.Unmarshal([]byte(tm.run(kimSub, 200, "list", "--json")), &rows); err != nil {
		t.Fatal(err)
	}
	for _, r := range rows {
		if r.Gone != (r.ID == "SHOP-2") {
			t.Errorf("%+v", r)
		}
	}
}

func TestListByAssignee(t *testing.T) {
	tm := newTeam(t)
	tm.rename(2, "Berg, Kim")
	tm.run(kimSub, 200, "edit", "SHOP-2", "--assignee", "Berg, Kim")
	for _, c := range []struct {
		args []string
		want string
	}{{[]string{"Berg, Kim"}, "SHOP-2"}, {[]string{""}, "SHOP-3"}, {[]string{"me", "none"}, "SHOP-2 SHOP-3"}} {
		args := []string{"list", "--json"}
		for _, a := range c.args {
			args = append(args, "--assignee", a)
		}
		var rows []struct{ ID string }
		if err := json.Unmarshal([]byte(tm.run(kimSub, 200, args...)), &rows); err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, r := range rows {
			got = append(got, r.ID)
		}
		if strings.Join(got, " ") != c.want {
			t.Errorf("%q: %q", c.args, got)
		}
	}
}

// A server of an earlier release does not start until somebody says which
// provider it had, and that has to be one.
func TestAdopt(t *testing.T) {
	data, store, _ := newStore(t)
	idp := oidctest.New(t)
	user := func(args ...string) (string, error) {
		cmd := serverCmd()
		cmd.SilenceUsage, cmd.SilenceErrors = true, true
		var o strings.Builder
		cmd.SetOut(&o)
		cmd.SetErr(&o)
		cmd.SetArgs(append([]string{"user"}, append(args, "--data", data)...))
		err := cmd.ExecuteContext(t.Context())
		return o.String(), err
	}
	if _, err := store.AddUser(db.Identity{Issuer: "https://x.example", Subject: "7"}, "robin"); err != nil {
		t.Fatal(err)
	}
	raw, err := sql.Open("sqlite", filepath.Join(data, db.FileName))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = raw.Close() }()
	if _, err := raw.Exec(`UPDATE identity SET issuer = ''`); err != nil {
		t.Fatal(err)
	}
	tokens := filepath.Join(stateDir(data), "tokens.json")
	if err := os.MkdirAll(stateDir(data), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(tokens, []byte(`[{"id":"a","name":"mine","created":"2026-10-01T00:00:00Z","hash":"h1","account":"7","user":"robin"},{"id":"b","name":"lost","created":"2026-10-01T00:00:00Z","hash":"h2","account":"9","user":"kim"}]`), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := hostedConfig(store, "http://127.0.0.1:1", everything)
	cfg.Issuer, cfg.ClientID, cfg.ClientSecret, cfg.State = idp.URL, "c", "s", stateDir(data)
	if _, err := web.NewHosted(cfg); err == nil || !strings.Contains(err.Error(), "user adopt") {
		t.Fatalf("it starts: %v", err)
	}
	if _, err := user("adopt", "--issuer", idp.URL+"/"); err == nil || store.Adopted() == nil {
		t.Errorf("another address than the provider's own: %v", err)
	}
	if _, err := user("adopt"); err == nil {
		t.Error("no issuer given")
	}
	got, err := user("adopt", "--issuer", idp.URL)
	if err != nil || !strings.Contains(got, "1 login(s)") || !strings.Contains(got, "1 access token(s) of nobody here: lost") {
		t.Errorf("%s %v", got, err)
	}
	u, err := store.Owner(db.Identity{Issuer: idp.URL, Subject: "7"})
	if err != nil || u.ID != 1 {
		t.Fatalf("%+v %v", u, err)
	}
	now, err := os.ReadFile(tokens)
	if err != nil || !strings.Contains(string(now), `"user_key": "`+u.Key+`"`) || strings.Contains(string(now), "account") || strings.Contains(string(now), "h2") {
		t.Errorf("%s %v", now, err)
	}
	srv, err := web.NewHosted(cfg)
	if err != nil {
		t.Fatal(err)
	}
	srv.Close()
}

func TestCreditByCommand(t *testing.T) {
	tm := newTeam(t)
	at := func(status string, args ...string) string {
		t.Helper()
		var o strings.Builder
		cmd := serverCmd()
		cmd.SilenceUsage, cmd.SilenceErrors = true, true
		cmd.SetOut(&o)
		cmd.SetErr(&o)
		cmd.SetArgs(append([]string{"user"}, append(args, "--data", tm.data, "--issuer", "https://id.example.com")...))
		if err := cmd.Execute(); (err == nil) != (status == "ok") {
			t.Fatalf("%v: %v %s", args, err, o.String())
		}
		return o.String()
	}
	list := at("ok", "list")
	if !strings.Contains(list, "no user's") || !strings.Contains(list, "  \"ana\"\n") {
		t.Fatalf("the list lacks the names that are left:\n%s", list)
	}
	at("no", "credit", "1")
	at("no", "credit", "1", "nobody of that name")
	at("no", "credit", "99", "ana")
	if got := at("ok", "credit", "1", "ana"); !strings.Contains(got, "are now theirs") {
		t.Error(got)
	}
	if list := at("ok", "list"); strings.Contains(list, "no user's") {
		t.Errorf("something is left:\n%s", list)
	}
}
