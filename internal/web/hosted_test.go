package web

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/oauth2"

	"github.com/hvish/taskroll/internal/db"
	"github.com/hvish/taskroll/internal/oidctest"
)

type hostedFixture struct {
	*oidctest.Provider
	h    *Hosted
	url  string
	data string
	db   *db.DB
}

func hosted(t *testing.T) *hostedFixture {
	t.Helper()
	p := oidctest.New(t)
	local, _ := fixture(t)
	f := &hostedFixture{Provider: p, data: filepath.Join(t.TempDir(), "server")}
	users, err := db.Create(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = users.Close() })
	if _, err := users.AddUser(db.Identity{Issuer: p.URL, Subject: "7"}, ""); err != nil {
		t.Fatal(err)
	}
	f.db = users
	srv := httptest.NewUnstartedServer(nil)
	f.url = "http://" + srv.Listener.Addr().String()
	h, err := NewHosted(HostedConfig{URL: f.url, Issuer: p.URL, ClientID: "taskroll-client", ClientSecret: "s3cret",
		State: f.data, Projects: func(int) Projects { return local.projects(session{}) }, Check: func() error { return nil }, Users: users,
		Run: func(_ int, actor string, req CommandRequest) (Ran, error) {
			return Ran{Output: actor + ": " + strings.Join(req.Args, " "), Write: req.Args[0] != "list"}, nil
		}})
	if err != nil {
		t.Fatal(err)
	}
	f.h = h
	srv.Config.Handler = h.Handler()
	srv.Start()
	t.Cleanup(srv.Close)
	return f
}

// browser is a client with its own cookies.
func browser(t *testing.T) *http.Client {
	t.Helper()
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	return &http.Client{Jar: jar}
}

func get(t *testing.T, c *http.Client, u string) (int, string, string) {
	t.Helper()
	res, err := c.Get(u)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	b, _ := io.ReadAll(res.Body)
	return res.StatusCode, string(b), res.Request.URL.String()
}

// csrfOf reads the page's write token, as the UI does.
func csrfOf(page string) string {
	_, rest, _ := strings.Cut(page, `name="taskroll-token" content="`)
	v, _, _ := strings.Cut(rest, `"`)
	return v
}

func post(t *testing.T, c *http.Client, u, body string, header map[string]string) (int, string) {
	t.Helper()
	r, err := http.NewRequest(http.MethodPost, u, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	r.Header.Set("Content-Type", "application/json")
	for k, v := range header {
		r.Header.Set(k, v)
	}
	res, err := c.Do(r)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	b, _ := io.ReadAll(res.Body)
	return res.StatusCode, string(b)
}

func TestHostedSignIn(t *testing.T) {
	f := hosted(t)
	c := browser(t)
	// A link to an item goes through the sign-in and lands on the item.
	status, page, at := get(t, c, f.url+"/d-001")
	if status != 200 || at != f.url+"/items/D-001" || csrfOf(page) == "" {
		t.Fatalf("link: %d at %s\n%s", status, at, page)
	}
	if _, meta, _ := get(t, c, f.url+"/api/meta"); !strings.Contains(meta, `"actor":"robin"`) || !strings.Contains(meta, `"hosted":true`) {
		t.Fatalf("meta: %s", meta)
	}
	write := map[string]string{"X-Taskroll-Token": csrfOf(page), "Origin": f.url}
	if status, body := post(t, c, f.url+"/api/items/D-001/status", `{"status":"done"}`, write); status != 200 || !strings.Contains(body, `"closed_by":"robin"`) {
		t.Fatalf("write: %d %s", status, body)
	}
	for name, h := range map[string]map[string]string{
		"no token":     {"Origin": f.url},
		"wrong token":  {"Origin": f.url, "X-Taskroll-Token": "x"},
		"other origin": {"Origin": "https://evil.example", "X-Taskroll-Token": csrfOf(page)},
		"no origin":    {"X-Taskroll-Token": csrfOf(page)},
	} {
		if status, _ := post(t, c, f.url+"/api/items/D-001/status", `{"status":"todo"}`, h); status != http.StatusForbidden {
			t.Errorf("%s: %d", name, status)
		}
	}
	edit := `{"title":{"from":"second","to":"Second"},"labels":{"from":[],"to":["ui"]}}`
	for name, h := range map[string]map[string]string{"no token": {"Origin": f.url}, "other origin": {"Origin": "https://evil.example", "X-Taskroll-Token": csrfOf(page)}} {
		if status, _ := post(t, c, f.url+"/api/items/D-002/edit", edit, h); status != http.StatusForbidden {
			t.Errorf("edit, %s: %d", name, status)
		}
	}
	if status, _ := post(t, browser(t), f.url+"/api/items/D-002/edit", edit, write); status != http.StatusUnauthorized {
		t.Errorf("edit without a session: %d", status)
	}
	if status, body := post(t, c, f.url+"/api/items/D-002/edit", edit, write); status != 200 {
		t.Errorf("edit: %d %s", status, body)
	}
	if status, _ := post(t, c, f.url+"/api/items/D-002/edit", edit, write); status != http.StatusConflict {
		t.Errorf("the same edit again: %d", status)
	}
	if status, _ := post(t, c, f.url+"/api/logout", `{}`, write); status != 200 {
		t.Fatalf("logout: %d", status)
	}
	if status, _, _ := get(t, c, f.url+"/api/items"); status != http.StatusUnauthorized {
		t.Errorf("after logout: %d", status)
	}
	log, err := os.ReadFile(filepath.Join(f.data, "audit.jsonl"))
	if err != nil || !strings.Contains(string(log), `"args":["status","D-001","done"`) || !strings.Contains(string(log), "sign-in") ||
		!strings.Contains(string(log), `"actor":"robin","via":"board","args":["edit","D-002","--title=Second","--add-label=ui"]}`) || !strings.Contains(string(log), "while you were editing") {
		t.Errorf("audit: %v\n%s", err, log)
	}
	// The provider's access token is nowhere in what the server keeps.
	for _, file := range []string{"audit.jsonl", "tokens.json"} {
		if raw, _ := os.ReadFile(filepath.Join(f.data, file)); strings.Contains(string(raw), "PROVIDER-ACCESS") {
			t.Errorf("%s holds the provider's access token", file)
		}
	}
}

func TestHostedRefusesSignIn(t *testing.T) {
	other, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]struct {
		breaks func(p *oidctest.Provider)
		want   int
		says   string
	}{
		"an account not listed": {func(p *oidctest.Provider) { p.Subject = "8" }, http.StatusForbidden, "account id <code>8</code>"},
		"a name is not an id": {func(p *oidctest.Provider) {
			p.Subject = "8"
			p.Tamper = func(m map[string]any) { m["preferred_username"] = "7" }
		}, http.StatusForbidden, "no access"},
		"another nonce":  {func(p *oidctest.Provider) { p.Tamper = func(m map[string]any) { m["nonce"] = "x" } }, http.StatusBadGateway, "could not be verified"},
		"another client": {func(p *oidctest.Provider) { p.Tamper = func(m map[string]any) { m["aud"] = "else" } }, http.StatusBadGateway, "could not be verified"},
		"another issuer": {func(p *oidctest.Provider) { p.Tamper = func(m map[string]any) { m["iss"] = "https://evil.example" } }, http.StatusBadGateway, "could not be verified"},
		"expired":        {func(p *oidctest.Provider) { p.Tamper = func(m map[string]any) { m["exp"] = 1 } }, http.StatusBadGateway, "could not be verified"},
		"another signer": {func(p *oidctest.Provider) { p.Signer = other }, http.StatusBadGateway, "could not be verified"},
		"markup in the name": {func(p *oidctest.Provider) {
			p.Subject = "8"
			p.Tamper = func(m map[string]any) { m["preferred_username"] = "<script>x" }
		}, http.StatusForbidden, "&lt;script&gt;x"},
	} {
		t.Run(name, func(t *testing.T) {
			f := hosted(t)
			c.breaks(f.Provider)
			b := browser(t)
			status, body, _ := get(t, b, f.url+"/")
			if status != c.want || !strings.Contains(body, c.says) {
				t.Errorf("%d, want %d with %q:\n%s", status, c.want, c.says, body)
			}
			if status, _, _ := get(t, b, f.url+"/api/items"); status != http.StatusUnauthorized {
				t.Errorf("reads items: %d", status)
			}
		})
	}
}

// An answer from the provider counts only in the browser that asked for it,
// so nobody can be signed in to somebody else's account by a link.
func TestHostedCallbackNeedsItsBrowser(t *testing.T) {
	f := hosted(t)
	first := browser(t)
	first.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	res, err := first.Get(f.url + "/login?to=//evil.example")
	if err != nil {
		t.Fatal(err)
	}
	_ = res.Body.Close()
	at, _ := url.Parse(res.Header.Get("Location"))
	f.Asked = at.Query()
	back := f.url + CallbackPath + "?code=c&state=" + url.QueryEscape(at.Query().Get("state"))
	if status, _, _ := get(t, browser(t), back); status != http.StatusBadRequest {
		t.Errorf("another browser: %d", status)
	}
	if status, _, _ := get(t, first, f.url+CallbackPath+"?code=c&state=x"); status != http.StatusBadRequest {
		t.Errorf("another state: %d", status)
	}
	// The failed answer used the attempt up.
	if status, _, _ := get(t, first, back); status != http.StatusBadRequest {
		t.Errorf("after a failure: %d", status)
	}
	// A return address elsewhere is dropped.
	res, err = first.Get(f.url + "/login?to=//evil.example")
	if err != nil {
		t.Fatal(err)
	}
	_ = res.Body.Close()
	at, _ = url.Parse(res.Header.Get("Location"))
	f.Asked = at.Query()
	res, err = first.Get(f.url + CallbackPath + "?code=c&state=" + url.QueryEscape(at.Query().Get("state")))
	if err != nil {
		t.Fatal(err)
	}
	_ = res.Body.Close()
	if res.StatusCode != http.StatusSeeOther || res.Header.Get("Location") != "/" {
		t.Errorf("return address: %d %s", res.StatusCode, res.Header.Get("Location"))
	}
}

func TestHostedTokens(t *testing.T) {
	f := hosted(t)
	c := browser(t)
	_, page, _ := get(t, c, f.url+"/")
	write := map[string]string{"X-Taskroll-Token": csrfOf(page), "Origin": f.url}
	status, body := post(t, c, f.url+"/api/tokens", `{"name":"laptop"}`, write)
	var made struct{ ID, Token string }
	if err := json.Unmarshal([]byte(body), &made); err != nil || status != 200 || made.Token == "" {
		t.Fatalf("create: %d %s", status, body)
	}
	if status, _ := post(t, c, f.url+"/api/tokens", `{"name":"laptop"}`, write); status != http.StatusUnprocessableEntity {
		t.Errorf("same name twice: %d", status)
	}
	if status, _ := post(t, c, f.url+"/api/tokens", `{"name":"a\nb"}`, write); status != http.StatusUnprocessableEntity {
		t.Errorf("a name of two lines: %d", status)
	}
	raw, err := os.ReadFile(filepath.Join(f.data, "tokens.json"))
	if err != nil || strings.Contains(string(raw), made.Token) {
		t.Errorf("the file holds the token itself (%v)", err)
	}
	if fi, err := os.Stat(filepath.Join(f.data, "tokens.json")); err != nil || fi.Mode().Perm() != 0o600 {
		t.Errorf("tokens.json: %v %v", fi.Mode(), err)
	}
	bearer := map[string]string{"Authorization": "Bearer " + made.Token}
	command := f.url + CommandPath
	if status, body := post(t, http.DefaultClient, command, `{"args":["done","D-001"]}`, bearer); status != 200 || !strings.Contains(body, "robin (laptop): done D-001") {
		t.Errorf("command: %d %s", status, body)
	}
	// Whoever it belongs to goes by the name of now, which they change on the
	// board; the next sign-in does not bring the provider's back.
	if status, body := post(t, c, f.url+"/api/me", `{"name":" Alex  Berg "}`, write); status != 200 || !strings.Contains(body, `"Alex Berg"`) {
		t.Errorf("a new name: %d %s", status, body)
	}
	for _, bad := range []string{`{"name":""}`, `{"name":"alex@example.com"}`, `{"name":"me"}`} {
		if status, _ := post(t, c, f.url+"/api/me", bad, write); status != http.StatusUnprocessableEntity {
			t.Errorf("%s: %d", bad, status)
		}
	}
	if status, _ := post(t, c, f.url+"/api/me", `{"name":"x"}`, nil); status != http.StatusForbidden {
		t.Errorf("a name from another site: %d", status)
	}
	again := browser(t)
	get(t, again, f.url+"/")
	for _, b := range []*http.Client{c, again} {
		if _, meta, _ := get(t, b, f.url+"/api/meta"); !strings.Contains(meta, `"actor":"Alex Berg"`) {
			t.Errorf("meta: %s", meta)
		}
	}
	if status, body := post(t, http.DefaultClient, command, `{"args":["list"]}`, bearer); status != 200 || !strings.Contains(body, `"Alex Berg (laptop): list`) {
		t.Errorf("%d %s", status, body)
	}
	// A token runs commands and nothing else, and a session never does.
	if status, _ := post(t, http.DefaultClient, f.url+"/api/tokens", `{"name":"more"}`, bearer); status != http.StatusUnauthorized {
		t.Errorf("a token made a token: %d", status)
	}
	if status, _ := post(t, c, command, `{"args":["list"]}`, write); status != http.StatusUnauthorized {
		t.Errorf("a session ran a command: %d", status)
	}
	if status, _ := post(t, http.DefaultClient, command, `{"args":["list"]}`, map[string]string{"Authorization": "Bearer "}); status != http.StatusUnauthorized {
		t.Errorf("an empty token: %d", status)
	}
	// It survives a restart, and stops with its user or its revocation.
	if _, err := NewHosted(f.h.cfg); err == nil || !strings.Contains(err.Error(), "another server") {
		t.Errorf("two servers on one directory: %v", err)
	}
	f.h.Close()
	next, err := NewHosted(f.h.cfg)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := next.tokens.use(made.Token, time.Now()); !ok {
		t.Error("a restart lost the token")
	}
	if _, err := f.db.SetActive(1, false); err != nil {
		t.Fatal(err)
	}
	if status, _ := post(t, http.DefaultClient, command, `{"args":["list"]}`, bearer); status != http.StatusUnauthorized {
		t.Errorf("after its user was stopped: %d", status)
	}
	if status, _, _ := get(t, c, f.url+"/api/items"); status != http.StatusUnauthorized {
		t.Errorf("a session of one who was stopped: %d", status)
	}
	if _, err := f.db.SetActive(1, true); err != nil {
		t.Fatal(err)
	}
	c = browser(t)
	_, page, _ = get(t, c, f.url+"/")
	write["X-Taskroll-Token"] = csrfOf(page)
	_, body = post(t, c, f.url+"/api/tokens", `{"name":"laptop"}`, write)
	if err := json.Unmarshal([]byte(body), &made); err != nil {
		t.Fatal(err)
	}
	bearer["Authorization"] = "Bearer " + made.Token
	if status, _ := post(t, http.DefaultClient, command, `{"args":["list"]}`, bearer); status != 200 {
		t.Errorf("a new token: %d", status)
	}
	if status, _ := post(t, c, f.url+"/api/tokens/"+made.ID+"/revoke", `{}`, write); status != 200 {
		t.Errorf("revoke: %d", status)
	}
	if status, _ := post(t, http.DefaultClient, command, `{"args":["list"]}`, bearer); status != http.StatusUnauthorized {
		t.Errorf("after revoking: %d", status)
	}
}

func TestHostedSessionEnds(t *testing.T) {
	f := hosted(t)
	c := browser(t)
	get(t, c, f.url+"/")
	if status, _, _ := get(t, c, f.url+"/api/items"); status != 200 {
		t.Fatalf("signed in: %d", status)
	}
	f.h.mu.Lock()
	f.h.now = func() time.Time { return time.Now().Add(sessionLife + time.Minute) }
	f.h.mu.Unlock()
	if status, _, _ := get(t, c, f.url+"/api/items"); status != http.StatusUnauthorized {
		t.Errorf("a week later: %d", status)
	}
}

func TestHostedHost(t *testing.T) {
	f := hosted(t)
	for path, want := range map[string]int{"/healthz": 200, "/": http.StatusMisdirectedRequest, "/login": http.StatusMisdirectedRequest, CommandPath: http.StatusMisdirectedRequest} {
		r := httptest.NewRequest(http.MethodGet, path, nil)
		r.Host = "evil.example"
		w := httptest.NewRecorder()
		f.h.Handler().ServeHTTP(w, r)
		if w.Code != want {
			t.Errorf("%s: %d, want %d", path, w.Code, want)
		}
	}
}

func TestHostedCookies(t *testing.T) {
	h := &Hosted{}
	c := h.cookie("session", "v", time.Hour)
	if c.Name != "__Host-taskroll_session" || !c.Secure || !c.HttpOnly || c.Path != "/" || c.Domain != "" || c.SameSite != http.SameSiteLaxMode {
		t.Errorf("%+v", c)
	}
}

func TestItemURL(t *testing.T) {
	for id, want := range map[string]string{"PAY-001": "https://t.example/PAY-001", "saved-cards": "https://t.example/items/saved-cards"} {
		if got := ItemURL("https://t.example", id); got != want {
			t.Errorf("%s: %s", id, got)
		}
	}
}

func TestHostedApproval(t *testing.T) {
	f := hosted(t)
	c := browser(t)
	verifier := oauth2.GenerateVerifier()
	q := url.Values{"port": {"40000"}, "state": {"0123456789abcdef"}, "challenge": {oauth2.S256ChallengeFromVerifier(verifier)}, "name": {"my laptop"}}
	// The sign-in on the way there keeps what the command asked.
	status, page, at := get(t, c, f.url+ApprovePath+"?"+q.Encode())
	if status != 200 || at != f.url+ApprovePath+"?"+q.Encode() {
		t.Fatalf("%d at %s", status, at)
	}
	write := map[string]string{"X-Taskroll-Token": csrfOf(page), "Origin": f.url}
	ask := func(port int, name string) (int, string) {
		body, _ := json.Marshal(map[string]any{"port": port, "state": q.Get("state"), "challenge": q.Get("challenge"), "name": name})
		return post(t, c, f.url+"/api/approve", string(body), write)
	}
	code := func() string {
		t.Helper()
		status, body := ask(40000, "my laptop")
		var reply struct{ Redirect string }
		if err := json.Unmarshal([]byte(body), &reply); err != nil || status != 200 {
			t.Fatalf("approve: %d %s", status, body)
		}
		u, err := url.Parse(reply.Redirect)
		if err != nil || u.Host != "127.0.0.1:40000" || u.Query().Get("state") != q.Get("state") || u.Query().Get("iss") != f.url {
			t.Fatalf("redirect: %s", reply.Redirect)
		}
		return u.Query().Get("code")
	}
	trade := func(code, verifier string) (int, string) {
		body, _ := json.Marshal(ExchangeRequest{Code: code, Verifier: verifier})
		status, raw := post(t, http.DefaultClient, f.url+ExchangePath, string(body), nil)
		var reply ExchangeReply
		_ = json.Unmarshal([]byte(raw), &reply)
		return status, reply.Token
	}
	runs := func(token string) bool {
		status, _ := post(t, http.DefaultClient, f.url+CommandPath, `{"args":["list"]}`, map[string]string{"Authorization": "Bearer " + token})
		return status == 200
	}

	first := code()
	status, one := trade(first, verifier)
	if status != 200 || !runs(one) {
		t.Fatalf("exchange: %d", status)
	}
	if status, _ := trade(first, verifier); status != http.StatusUnauthorized {
		t.Errorf("a code used twice: %d", status)
	}
	stolen := code()
	if status, _ := trade(stolen, oauth2.GenerateVerifier()); status != http.StatusUnauthorized {
		t.Errorf("a code without its verifier: %d", status)
	}
	if status, _ := trade(stolen, verifier); status != http.StatusUnauthorized {
		t.Errorf("a code after a wrong try: %d", status)
	}
	// Signing the same machine in again replaces its token.
	if _, two := trade(code(), verifier); !runs(two) || runs(one) {
		t.Error("the new token does not replace the old one")
	}
	late := code()
	f.h.mu.Lock()
	f.h.now = func() time.Time { return time.Now().Add(approvalLife + time.Second) }
	f.h.mu.Unlock()
	if status, _ := trade(late, verifier); status != http.StatusUnauthorized {
		t.Errorf("a late code: %d", status)
	}
	if status, _ := ask(80, "x"); status != http.StatusUnprocessableEntity {
		t.Errorf("a system port: %d", status)
	}
	if status, _ := ask(40000, "<b>"); status != http.StatusUnprocessableEntity {
		t.Errorf("a name with markup: %d", status)
	}
	if status, _ := post(t, c, f.url+"/api/approve", `{}`, nil); status != http.StatusForbidden {
		t.Errorf("an approval from another site: %d", status)
	}
}

// One account cannot take the places of the others.
func TestHostedApprovalsPerAccount(t *testing.T) {
	f := hosted(t)
	c := browser(t)
	_, page, _ := get(t, c, f.url+"/")
	write := map[string]string{"X-Taskroll-Token": csrfOf(page), "Origin": f.url}
	body := `{"port":40000,"state":"0123456789abcdef","challenge":"` + strings.Repeat("a", 43) + `","name":"x"}`
	for i := range maxPending + 1 {
		want := http.StatusOK
		if i == maxPending {
			want = http.StatusTooManyRequests
		}
		if status, got := post(t, c, f.url+"/api/approve", body, write); status != want {
			t.Errorf("approval %d: %d %s", i+1, status, got)
		}
	}
	f.h.mu.Lock()
	f.h.now = func() time.Time { return time.Now().Add(approvalLife + time.Second) }
	f.h.mu.Unlock()
	if status, got := post(t, c, f.url+"/api/approve", body, write); status != http.StatusOK {
		t.Errorf("once the first are over: %d %s", status, got)
	}
}

// However many answers come in, the provider is asked about a few at a time.
func TestHostedAsksTheProviderInTurn(t *testing.T) {
	f := hosted(t)
	c := browser(t)
	c.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	res, err := c.Get(f.url + "/login")
	if err != nil {
		t.Fatal(err)
	}
	_ = res.Body.Close()
	at, _ := url.Parse(res.Header.Get("Location"))
	f.Asked = at.Query()
	var now, most atomic.Int32
	f.Tamper = func(map[string]any) {
		n := now.Add(1)
		for m := most.Load(); n > m && !most.CompareAndSwap(m, n); m = most.Load() {
		}
		time.Sleep(50 * time.Millisecond)
		now.Add(-1)
	}
	var wg sync.WaitGroup
	for range 3 * maxAsking {
		wg.Go(func() {
			r, _ := http.NewRequest(http.MethodGet, f.url+CallbackPath+"?code=c&state="+url.QueryEscape(at.Query().Get("state")), nil)
			for _, k := range res.Cookies() {
				r.AddCookie(k)
			}
			res, err := http.DefaultTransport.RoundTrip(r)
			if err != nil {
				t.Error(err)
				return
			}
			_ = res.Body.Close()
			if res.StatusCode != http.StatusSeeOther {
				t.Errorf("%d", res.StatusCode)
			}
		})
	}
	wg.Wait()
	if n := most.Load(); n > maxAsking {
		t.Errorf("the provider was asked about %d at once", n)
	}
}

func TestReturnTo(t *testing.T) {
	for raw, want := range map[string]string{
		"/": "/", "/items/D-001": "/items/D-001", "/approve?name=a&port=1": "/approve?name=a&port=1", "/items/D-001?x=1": "/items/D-001",
		"/list?status=todo&text=a+%26+b&x=1": "/list?status=todo&text=a+%26+b", "/?item=D-001": "/?item=D-001", "/epics": "/epics", "/epics/x": "",
		"//evil.example": "", "https://evil.example/": "", "/api/items": "", "/login": "", "": "", "/\\evil.example": "",
	} {
		if got := returnTo(raw); got != want {
			t.Errorf("%q: %q, want %q", raw, got, want)
		}
	}
}

// A session is of one login: it ends when that is somebody else's, or nobody's.
func TestHostedUnlink(t *testing.T) {
	f := hosted(t)
	c := browser(t)
	get(t, c, f.url+"/")
	login := db.Identity{Issuer: f.URL, Subject: "7"}
	if _, err := f.db.Unlink(login); err != nil {
		t.Fatal(err)
	}
	if status, _, _ := get(t, c, f.url+"/api/items"); status != http.StatusUnauthorized {
		t.Errorf("without its login: %d", status)
	}
	if _, err := f.db.AddUser(login, "kim"); err != nil {
		t.Fatal(err)
	}
	if status, _, _ := get(t, c, f.url+"/api/items"); status != http.StatusUnauthorized {
		t.Errorf("as somebody else: %d", status)
	}
}

// The same id at another provider opens nothing.
func TestHostedAnotherProvider(t *testing.T) {
	f := hosted(t)
	other := oidctest.New(t)
	f.h.Close()
	f.h.cfg.Issuer, f.h.provider = other.URL, discovery{}
	next, err := NewHosted(f.h.cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer next.Close()
	if status, body, _ := get(t, browser(t), f.url+"/"); status != http.StatusForbidden || !strings.Contains(body, "account id <code>7</code>") {
		t.Errorf("%d %s", status, body)
	}
	if _, err := f.db.Link(1, db.Identity{Issuer: other.URL, Subject: "7"}); err != nil {
		t.Fatal(err)
	}
	if status, _, _ := get(t, browser(t), f.url+"/"); status != http.StatusOK {
		t.Errorf("once linked: %d", status)
	}
}

// The tokens of an earlier release wait for somebody to say the provider. The
// ones that are nobody's go, and the file as it was stays.
func TestTokensOfAnEarlierRelease(t *testing.T) {
	f := hosted(t)
	path := filepath.Join(f.data, "tokens.json")
	raw := `[{"id":"a","name":"old","created":"2026-10-01T00:00:00Z","hash":"` + hashOf("taskroll_x") + `","account":"3","user":"robin"},
		{"id":"b","name":"off","created":"2026-10-01T00:00:00Z","hash":"` + hashOf("taskroll_y") + `","account":"7","user":"kim"}]`
	if err := os.WriteFile(path, []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := Adopt(f.data, f.URL, f.db); err == nil || !strings.Contains(err.Error(), "another server") {
		t.Errorf("beside a running server: %v", err)
	}
	f.h.Close()
	if _, err := NewHosted(f.h.cfg); err == nil || !strings.Contains(err.Error(), "user adopt") {
		t.Fatalf("it starts with tokens of no known provider: %v", err)
	}
	// 7 is a login here, but of a provider that is known, and who knows which
	// one the token's was: cli's TestAdopt has one that is somebody's.
	n, dropped, err := Adopt(f.data, f.URL, f.db)
	if err != nil || n != 0 || !slices.Equal(dropped, []string{"old", "off"}) {
		t.Errorf("%d %v %v", n, dropped, err)
	}
	if was, err := os.ReadFile(path + ".old"); err != nil || !strings.Contains(string(was), hashOf("taskroll_x")) {
		t.Errorf("the file as it was: %s %v", was, err)
	}
	next, err := NewHosted(f.h.cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer next.Close()
	for _, raw := range []string{"taskroll_x", "taskroll_y"} {
		if _, ok := next.tokens.use(raw, time.Now()); ok {
			t.Error("a token of nobody works")
		}
	}
}

// Who was stopped or unlinked and comes back does so without the sessions,
// approvals and tokens of before, used meanwhile or not.
func TestHostedAccessEndsForGood(t *testing.T) {
	f := hosted(t)
	login := db.Identity{Issuer: f.URL, Subject: "7"}
	c := browser(t)
	_, page, _ := get(t, c, f.url+"/")
	status, body := post(t, c, f.url+"/api/tokens", `{"name":"laptop"}`, map[string]string{"X-Taskroll-Token": csrfOf(page), "Origin": f.url})
	var made struct{ Token string }
	if err := json.Unmarshal([]byte(body), &made); err != nil || status != 200 {
		t.Fatalf("%d %s", status, body)
	}
	run := func() int {
		status, _ := post(t, http.DefaultClient, f.url+CommandPath, `{"args":["list"]}`, map[string]string{"Authorization": "Bearer " + made.Token})
		return status
	}
	items := func(c *http.Client) int { status, _, _ := get(t, c, f.url+"/api/items"); return status }
	approve := func() string { // as the page does, for a command that waits
		u, err := f.db.User(1)
		if err != nil {
			t.Fatal(err)
		}
		code := secret()
		f.h.mu.Lock()
		f.h.approvals[sha256.Sum256([]byte(code))] = approval{user: 1, key: u.Key, actor: "robin", name: "x", challenge: oauth2.S256ChallengeFromVerifier("v"), expires: time.Now().Add(time.Minute)}
		f.h.mu.Unlock()
		return code
	}
	exchange := func(code string) int {
		status, _ := post(t, http.DefaultClient, f.url+ExchangePath, `{"code":"`+code+`","verifier":"v"}`, nil)
		return status
	}
	if items(c) != 200 || run() != 200 || exchange(approve()) != 200 {
		t.Fatal("no access to begin with")
	}
	must := func(_ db.User, err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	// Unlinked: the login's sessions end, the user's token stays.
	must(f.db.Unlink(login))
	must(f.db.Link(1, login))
	if items(c) != http.StatusUnauthorized || run() != 200 {
		t.Error("a session came back with its login, or the token went")
	}
	c = browser(t)
	get(t, c, f.url+"/")
	code := approve()
	must(f.db.SetActive(1, false))
	if got := exchange(approve()); got != http.StatusUnauthorized {
		t.Errorf("an approval of one who is stopped: %d", got)
	}
	must(f.db.SetActive(1, true))
	if items(c) != http.StatusUnauthorized || run() != http.StatusUnauthorized || exchange(code) != http.StatusUnauthorized {
		t.Error("a session, a token or an approval came back")
	}
	again := browser(t)
	if _, page, _ = get(t, again, f.url+"/"); items(again) != 200 {
		t.Error("they cannot sign in again")
	}
	if _, body, _ := get(t, again, f.url+"/api/tokens"); strings.Contains(body, "laptop") {
		t.Errorf("a dead token is listed: %s", body)
	}
	if status, _ := post(t, again, f.url+"/api/tokens", `{"name":"laptop"}`, map[string]string{"X-Taskroll-Token": csrfOf(page), "Origin": f.url}); status != 200 {
		t.Errorf("its name is not free: %d", status)
	}
}

// A token goes by more than a number, which in another database is somebody
// else's.
func TestTokenInAnotherDatabase(t *testing.T) {
	f := hosted(t)
	u, err := f.db.User(1)
	if err != nil {
		t.Fatal(err)
	}
	raw, _, err := f.h.tokens.create(u.ID, u.Key, "x", false, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	other, err := db.Create(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = other.Close() }()
	if u, err := other.AddUser(db.Identity{Issuer: f.URL, Subject: "8"}, "kim"); err != nil || u.ID != 1 {
		t.Fatalf("%+v %v", u, err)
	}
	f.h.cfg.Users = other
	if status, _ := post(t, http.DefaultClient, f.url+CommandPath, `{"args":["list"]}`, map[string]string{"Authorization": "Bearer " + raw}); status != http.StatusUnauthorized {
		t.Errorf("another user 1 has the token: %d", status)
	}
}

// broken is a database that stops answering.
type broken struct{ *db.DB }

func (broken) User(int) (db.User, error) { return db.User{ID: 1, Active: true}, errors.New("disk") }
func (broken) Owner(db.Identity) (db.User, error) {
	return db.User{ID: 1, Active: true}, errors.New("disk")
}

func TestHostedFailsClosed(t *testing.T) {
	f := hosted(t)
	c := browser(t)
	get(t, c, f.url+"/")
	u, err := f.db.User(1)
	if err != nil {
		t.Fatal(err)
	}
	raw, _, err := f.h.tokens.create(1, u.Key, "x", false, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	f.h.mu.Lock()
	f.h.approvals[sha256.Sum256([]byte("code"))] = approval{user: 1, key: u.Key, name: "y", challenge: oauth2.S256ChallengeFromVerifier("v"), expires: time.Now().Add(time.Minute)}
	f.h.mu.Unlock()
	f.h.cfg.Users = broken{f.db}
	if status, body, _ := get(t, c, f.url+"/api/items"); status != 500 || strings.Contains(body, "disk") {
		t.Errorf("session: %d %s", status, body)
	}
	if status, body := post(t, http.DefaultClient, f.url+CommandPath, `{"args":["list"]}`, map[string]string{"Authorization": "Bearer " + raw}); status != 500 || strings.Contains(body, "disk") {
		t.Errorf("token: %d %s", status, body)
	}
	if status, body := post(t, http.DefaultClient, f.url+ExchangePath, `{"code":"code","verifier":"v"}`, nil); status != 500 || strings.Contains(body, "disk") {
		t.Errorf("exchange: %d %s", status, body)
	}
}

// With no user the server runs, and admits nobody.
func TestHostedNoUsers(t *testing.T) {
	f := hosted(t)
	if _, err := f.db.SetActive(1, false); err != nil {
		t.Fatal(err)
	}
	if status, body, _ := get(t, browser(t), f.url+"/"); status != http.StatusForbidden || !strings.Contains(body, "account id <code>7</code>") {
		t.Errorf("%d %s", status, body)
	}
}

// Strangers asking for the sign-in while the provider hangs share one
// attempt and one failure, instead of a queue.
func TestDiscoveryIsShared(t *testing.T) {
	var asked atomic.Int32
	release := make(chan struct{})
	idp := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		asked.Add(1)
		<-release
		http.Error(w, "down", http.StatusServiceUnavailable)
	}))
	defer idp.Close()
	var d discovery
	errs := make(chan error)
	for range 20 {
		go func() {
			_, err := d.get(t.Context(), idp.URL)
			errs <- err
		}()
	}
	time.Sleep(100 * time.Millisecond)
	close(release)
	for range 20 {
		if err := <-errs; err == nil {
			t.Error("a provider that is down was found")
		}
	}
	if _, err := d.get(t.Context(), idp.URL); err == nil || asked.Load() != 1 {
		t.Errorf("asked %d times (%v)", asked.Load(), err)
	}
}
