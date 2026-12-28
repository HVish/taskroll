package web

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"math/big"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// provider is an OpenID Connect provider that signs in whoever it is told to.
type provider struct {
	t       *testing.T
	srv     *httptest.Server
	key     *rsa.PrivateKey
	subject string
	// tamper changes the ID token's claims before it is signed.
	tamper func(claims map[string]any)
	// signer signs instead of key, for a token from somebody else.
	signer *rsa.PrivateKey
	asked  url.Values
}

func newProvider(t *testing.T) *provider {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	p := &provider{t: t, key: key, subject: "7"}
	b64 := base64.RawURLEncoding.EncodeToString
	mux := http.NewServeMux()
	mux.HandleFunc("GET /.well-known/openid-configuration", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, 200, map[string]any{"issuer": p.srv.URL, "authorization_endpoint": p.srv.URL + "/authorize", "token_endpoint": p.srv.URL + "/token",
			"jwks_uri": p.srv.URL + "/keys", "id_token_signing_alg_values_supported": []string{"RS256"}})
	})
	mux.HandleFunc("GET /keys", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, 200, map[string]any{"keys": []any{map[string]any{"kty": "RSA", "alg": "RS256", "use": "sig", "kid": "k",
			"n": b64(key.N.Bytes()), "e": b64(big.NewInt(int64(key.E)).Bytes())}}})
	})
	mux.HandleFunc("GET /authorize", func(w http.ResponseWriter, r *http.Request) {
		p.asked = r.URL.Query()
		http.Redirect(w, r, p.asked.Get("redirect_uri")+"?code=c&state="+url.QueryEscape(p.asked.Get("state")), http.StatusFound)
	})
	mux.HandleFunc("POST /token", func(w http.ResponseWriter, r *http.Request) {
		sum := sha256.Sum256([]byte(r.FormValue("code_verifier")))
		if b64(sum[:]) != p.asked.Get("code_challenge") || p.asked.Get("code_challenge_method") != "S256" {
			http.Error(w, "pkce", http.StatusBadRequest)
			return
		}
		claims := map[string]any{"iss": p.srv.URL, "aud": "taskroll-client", "sub": p.subject, "nonce": p.asked.Get("nonce"),
			"preferred_username": "robin", "iat": time.Now().Unix(), "exp": time.Now().Add(time.Hour).Unix()}
		if p.tamper != nil {
			p.tamper(claims)
		}
		signer := p.key
		if p.signer != nil {
			signer = p.signer
		}
		body, _ := json.Marshal(claims)
		signed := b64([]byte(`{"alg":"RS256","kid":"k"}`)) + "." + b64(body)
		digest := sha256.Sum256([]byte(signed))
		sig, _ := rsa.SignPKCS1v15(rand.Reader, signer, crypto.SHA256, digest[:])
		writeJSON(w, 200, map[string]any{"access_token": "PROVIDER-ACCESS-TOKEN", "token_type": "bearer", "id_token": signed + "." + b64(sig)})
	})
	p.srv = httptest.NewServer(mux)
	t.Cleanup(p.srv.Close)
	return p
}

type hostedFixture struct {
	*provider
	h    *Hosted
	url  string
	data string
}

func hosted(t *testing.T) *hostedFixture {
	t.Helper()
	p := newProvider(t)
	local, _ := fixture(t)
	f := &hostedFixture{provider: p, data: filepath.Join(t.TempDir(), "server")}
	srv := httptest.NewUnstartedServer(nil)
	f.url = "http://" + srv.Listener.Addr().String()
	h, err := NewHosted(HostedConfig{URL: f.url, Issuer: p.srv.URL, ClientID: "taskroll-client", ClientSecret: "s3cret", Accounts: []string{"7"},
		State: f.data, Open: local.Open, Run: func(actor string, args []string) (string, bool, error) {
			return actor + ": " + strings.Join(args, " "), args[0] != "list", nil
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
	if status, _ := post(t, c, f.url+"/api/logout", `{}`, write); status != 200 {
		t.Fatalf("logout: %d", status)
	}
	if status, _, _ := get(t, c, f.url+"/api/items"); status != http.StatusUnauthorized {
		t.Errorf("after logout: %d", status)
	}
	log, err := os.ReadFile(filepath.Join(f.data, "audit.jsonl"))
	if err != nil || !strings.Contains(string(log), `"args":["status","D-001","done"`) || !strings.Contains(string(log), "sign-in") {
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
		breaks func(p *provider)
		want   int
		says   string
	}{
		"an account not listed": {func(p *provider) { p.subject = "8" }, http.StatusForbidden, "account id <code>8</code>"},
		"a name is not an id": {func(p *provider) {
			p.subject = "8"
			p.tamper = func(m map[string]any) { m["preferred_username"] = "7" }
		}, http.StatusForbidden, "no access"},
		"another nonce":  {func(p *provider) { p.tamper = func(m map[string]any) { m["nonce"] = "x" } }, http.StatusBadGateway, "could not be verified"},
		"another client": {func(p *provider) { p.tamper = func(m map[string]any) { m["aud"] = "else" } }, http.StatusBadGateway, "could not be verified"},
		"another issuer": {func(p *provider) { p.tamper = func(m map[string]any) { m["iss"] = "https://evil.example" } }, http.StatusBadGateway, "could not be verified"},
		"expired":        {func(p *provider) { p.tamper = func(m map[string]any) { m["exp"] = 1 } }, http.StatusBadGateway, "could not be verified"},
		"another signer": {func(p *provider) { p.signer = other }, http.StatusBadGateway, "could not be verified"},
		"markup in the name": {func(p *provider) {
			p.subject = "8"
			p.tamper = func(m map[string]any) { m["preferred_username"] = "<script>x" }
		}, http.StatusForbidden, "&lt;script&gt;x"},
	} {
		t.Run(name, func(t *testing.T) {
			f := hosted(t)
			c.breaks(f.provider)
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
	f.asked = at.Query()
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
	f.asked = at.Query()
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
	// It survives a restart, and stops with its account or its revocation.
	again := f.h.cfg
	next, err := NewHosted(again)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := next.tokens.use(made.Token, time.Now()); !ok {
		t.Error("a restart lost the token")
	}
	f.h.cfg.Accounts = []string{"9"}
	if status, _ := post(t, http.DefaultClient, command, `{"args":["list"]}`, bearer); status != http.StatusUnauthorized {
		t.Errorf("after its account lost access: %d", status)
	}
	f.h.cfg.Accounts = []string{"7"}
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
