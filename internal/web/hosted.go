package web

import (
	"cmp"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"log"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"

	"github.com/hvish/taskroll"
)

// Hosted serves projects to several people and their machines, behind a
// proxy that adds HTTPS. Its defences, beside the headers and the escaping
// it shares with the local server:
//
//   - A person signs in with an OpenID Connect provider (authorization code
//     flow with PKCE, state and nonce), and gets in only if the provider's id
//     for them is listed. The provider's own access token is dropped at once:
//     with some providers it carries all of the person's rights.
//   - The session is a random value in a __Host- cookie, kept in memory: it
//     ends with the server, and no other site or subdomain can set it.
//   - A write from the board carries the session's own second token in a
//     header, and this server's Origin.
//   - A command brings an access token in the Authorization header, and a
//     cookie never works in its place, so no web page can send one. Only a
//     token's hash is stored, and it stops working with its account.
//   - What an account may see and change is decided below all of this: a
//     request is handed only the projects of its account (db.View).
type Hosted struct {
	*Server
	cfg       HostedConfig
	tokens    *tokenStore
	audit     *auditLog
	loopback  bool // plain http on this machine, for development and tests
	mu        sync.Mutex
	sessions  map[[32]byte]hostedSession
	approvals map[[32]byte]approval
	running   chan struct{}
	asking    chan struct{} // sign-ins the provider is being asked about
	provider  discovery
	now       func() time.Time
	unlock    func()
}

// HostedConfig is what a hosted server is started with.
type HostedConfig struct {
	URL          string // the origin people use, from taskroll.ServerURL
	Issuer       string
	ClientID     string
	ClientSecret string
	Accounts     []string // provider account ids ("sub") that get in; none means nobody does
	State        string   // directory for the tokens and the log of changes
	// Projects are what an account may see and change.
	Projects func(account string) Projects
	// SignedIn is told of an account that signs in, by the name it can be shown
	// by, if any, and returns the name it goes by.
	SignedIn func(account, name string) (string, error)
	// Name is what an account goes by, "" for one that is not known.
	Name func(account string) (string, error)
	// Run runs one command for an account, as actor.
	Run func(account, actor string, req CommandRequest) (Ran, error)
	// Check reports whether the records can be read.
	Check func() error
}

// Ran is what a command did: what it printed, whether it is one that changes
// something, the project it was about, if one, and what the log of changes
// says of it beside its arguments.
type Ran struct {
	Output  string
	Write   bool
	Project string
	Detail  []string
}

// CallbackPath is the redirect address to register with the provider.
const CallbackPath = "/login/callback"

// CommandPath is where the command line sends its commands.
const CommandPath = "/api/v1/command"

// CommandRequest is one command, as typed after the program's name.
type CommandRequest struct {
	Args []string `json:"args"`
	// Project and Component are what the repository it was typed in names.
	Project   string `json:"project,omitempty"`
	Component string `json:"component,omitempty"`
}

// CommandReply is what the command printed, and why it failed if it did.
type CommandReply struct {
	Output string `json:"output"`
	Error  string `json:"error,omitempty"`
}

const (
	maxCommand  = 256 << 10
	maxRunning  = 8 // commands at once; the rest wait
	maxAsking   = 8 // sign-ins at once; the rest wait
	sessionLife = 7 * 24 * time.Hour
	loginLife   = 10 * time.Minute
	askingWait  = 10 * time.Second
)

type hostedSession struct {
	session
	expires time.Time
}

// ItemURL is an item's permanent link on the server at origin: the bare id
// for a numbered one, /items/ for one named by a slug.
func ItemURL(origin, id string) string {
	if taskroll.Numbered(id) {
		return origin + "/" + id
	}
	return origin + "/items/" + url.PathEscape(id)
}

// NewHosted checks the configuration and opens the state directory.
func NewHosted(cfg HostedConfig) (*Hosted, error) {
	u, err := url.Parse(cfg.URL)
	if err != nil {
		return nil, err
	}
	if err := issuerURL(cfg.Issuer); err != nil {
		return nil, err
	}
	if cfg.ClientID == "" || cfg.ClientSecret == "" {
		return nil, errors.New("the client id and secret must not be empty")
	}
	if slices.Contains(cfg.Accounts, "") {
		return nil, errors.New("an account's id must not be empty")
	}
	unlock, err := lockState(cfg.State)
	if err != nil {
		return nil, err
	}
	opened := false
	defer func() {
		if !opened {
			unlock()
		}
	}()
	tokens, err := openTokens(cfg.State)
	if err != nil {
		return nil, err
	}
	audit, err := openAudit(cfg.State)
	if err != nil {
		return nil, err
	}
	h := &Hosted{
		Server: &Server{projects: func(s session) Projects { return cfg.Projects(s.account) }, host: u.Host}, cfg: cfg, tokens: tokens, audit: audit,
		loopback: u.Scheme == "http", sessions: map[[32]byte]hostedSession{}, approvals: map[[32]byte]approval{}, running: make(chan struct{}, maxRunning), asking: make(chan struct{}, maxAsking), now: time.Now,
	}
	h.changed = func(s session, project string, args []string, err error) {
		audit.add(h.now(), auditEntry{Account: s.account, Actor: s.actor, Via: "board", Project: project, Args: args}, err)
	}
	h.unlock = unlock
	opened = true
	return h, nil
}

// Close gives the state directory up, for another server to use.
func (h *Hosted) Close() { h.unlock() }

// issuerURL checks an issuer as a server's address is checked, but for the
// path some providers have.
func issuerURL(issuer string) error {
	u, err := url.Parse(issuer)
	if err != nil {
		return err
	}
	if _, err := taskroll.ServerURL(u.Scheme + "://" + u.Host); err != nil {
		return fmt.Errorf("issuer: %w", err)
	}
	return nil
}

// Serve runs until ctx ends, then lets the requests in progress finish.
func (h *Hosted) Serve(ctx context.Context, ln net.Listener) error {
	srv := &http.Server{
		Handler:           h.Handler(),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      60 * time.Second,
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    16 << 10,
	}
	done := make(chan error, 1)
	go func() {
		<-ctx.Done()
		grace, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		done <- srv.Shutdown(grace)
	}()
	if err := srv.Serve(ln); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return <-done
}

// Handler is the whole hosted application, behind its guards.
func (h *Hosted) Handler() http.Handler {
	in := http.NewServeMux() // needs a session
	h.routes(in)
	in.HandleFunc("GET /api/tokens", h.listTokens)
	in.HandleFunc("POST /api/tokens", h.createToken)
	in.HandleFunc("POST /api/tokens/{id}/revoke", h.revokeToken)
	in.HandleFunc("POST /api/logout", h.logout)
	in.HandleFunc("GET "+ApprovePath, h.page)
	in.HandleFunc("POST /api/approve", h.approve)
	member := h.members(in)

	mux := http.NewServeMux()
	mux.Handle("/", member)
	mux.Handle("GET /assets/", in) // the UI's code: public, and no data
	mux.HandleFunc("GET /login", h.login)
	mux.HandleFunc("GET "+CallbackPath, h.callback)
	mux.HandleFunc("GET /signed-out", func(w http.ResponseWriter, _ *http.Request) {
		notice(w, http.StatusOK, "You are signed out", `<p><a href="/">Sign in again</a></p>`)
	})
	mux.HandleFunc("POST "+CommandPath, h.command)
	mux.HandleFunc("POST "+ExchangePath, h.exchange)
	// The short link: /SHOP-12 opens the item, whoever asks and whether or
	// not it exists, so the redirect tells a stranger nothing.
	mux.HandleFunc("GET /{id}", func(w http.ResponseWriter, r *http.Request) {
		if id := strings.ToUpper(r.PathValue("id")); taskroll.Numbered(id) {
			http.Redirect(w, r, "/items/"+id, http.StatusFound)
			return
		}
		member.ServeHTTP(w, r)
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		secure(w.Header())
		// The one answer a health check gets without naming the host.
		if r.Method == http.MethodGet && r.URL.Path == "/healthz" {
			if err := h.cfg.Check(); err != nil {
				log.Printf("health: %v", err)
				http.Error(w, "unhealthy", http.StatusServiceUnavailable)
				return
			}
			_, _ = w.Write([]byte("ok\n"))
			return
		}
		if !strings.EqualFold(r.Host, h.host) {
			http.Error(w, "wrong host", http.StatusMisdirectedRequest)
			return
		}
		mux.ServeHTTP(w, r)
	})
}

// members admits a request with a live session, and a write only from this
// server's own page.
func (h *Hosted) members(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s, ok := h.sessionOf(r)
		if !ok {
			if to := returnTo(r.URL.RequestURI()); r.Method == http.MethodGet && to != "" {
				http.Redirect(w, r, "/login?to="+url.QueryEscape(to), http.StatusSeeOther)
				return
			}
			fail(w, http.StatusUnauthorized, errors.New("your session has ended; reload the page to sign in again"))
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			if !equal(r.Header.Get("X-Taskroll-Token"), s.csrf) || r.Header.Get("Origin") != h.cfg.URL {
				http.Error(w, "forbidden", http.StatusForbidden)
				return
			}
			if !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
				http.Error(w, "json only", http.StatusUnsupportedMediaType)
				return
			}
			r.Body = limited(w, r)
		}
		next.ServeHTTP(w, withSession(r, s))
	})
}

func equal(a, b string) bool { return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1 }

// secret is 256 random bits, as text that needs no quoting anywhere.
func secret() string {
	b := make([]byte, 32)
	_, _ = rand.Read(b) // never fails: crypto/rand ends the program instead
	return base64.RawURLEncoding.EncodeToString(b)
}

// cookie makes one of the server's cookies. The __Host- prefix has browsers
// refuse it unless this very host set it over HTTPS. SameSite is Lax, not
// Strict, so that a link to an item from another site opens the item.
func (h *Hosted) cookie(name, value string, life time.Duration) *http.Cookie {
	c := &http.Cookie{Name: h.cookieName(name), Value: value, Path: "/", HttpOnly: true, Secure: !h.loopback, SameSite: http.SameSiteLaxMode, MaxAge: int(life.Seconds())}
	if value == "" {
		c.MaxAge = -1
	}
	return c
}

func (h *Hosted) cookieName(name string) string {
	if h.loopback {
		return "taskroll_" + name
	}
	return "__Host-taskroll_" + name
}

func (h *Hosted) sessionOf(r *http.Request) (session, bool) {
	c, err := r.Cookie(h.cookieName("session"))
	if err != nil {
		return session{}, false
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	s, ok := h.sessions[sha256.Sum256([]byte(c.Value))]
	if !ok || !h.now().Before(s.expires) {
		return session{}, false
	}
	return s.session, true
}

func (h *Hosted) logout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(h.cookieName("session")); err == nil {
		h.mu.Lock()
		delete(h.sessions, sha256.Sum256([]byte(c.Value)))
		h.mu.Unlock()
	}
	http.SetCookie(w, h.cookie("session", "", 0))
	writeJSON(w, http.StatusOK, struct{}{})
}

// returnTo is where a sign-in may lead: one of the server's own pages, built
// anew from its parts so that nothing else survives, or "".
func returnTo(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || len(raw) > 1000 || u.Host != "" || u.Scheme != "" {
		return ""
	}
	if u.Path == ApprovePath {
		return (&url.URL{Path: ApprovePath, RawQuery: u.Query().Encode()}).String()
	}
	if !isPage(u.Path) {
		return ""
	}
	kept := url.Values{}
	for _, k := range viewQuery {
		if v := u.Query().Get(k); v != "" {
			kept.Set(k, v)
		}
	}
	to := (&url.URL{Path: u.Path}).EscapedPath()
	if len(kept) > 0 {
		to += "?" + kept.Encode()
	}
	return to
}

// viewQuery is what the UI keeps in an address: the filters and the item in
// the panel (web/src/lib/route.ts writes them).
var viewQuery = []string{"status", "epic", "type", "label", "component", "assignee", "size", "text", "ready", "blocked", "all", "item"}

// attempt is one sign-in in progress. It travels in the browser's own
// cookie, so the server keeps nothing for a stranger, and an answer from the
// provider only counts in the browser that asked.
type attempt struct {
	State, Nonce, Verifier, To string
}

// discovery finds the identity provider on first use, so the server starts,
// and tokens work, while the provider is down. Everyone waiting shares one
// attempt, and a failure answers for retryAfter, so that strangers asking for
// the sign-in cannot queue up behind a provider that hangs.
type discovery struct {
	mu     sync.Mutex
	p      *oidc.Provider
	err    error
	failed time.Time
	trying chan struct{} // closed when the attempt ends; nil when there is none
}

const retryAfter = 5 * time.Second

func (d *discovery) get(ctx context.Context, issuer string) (*oidc.Provider, error) {
	d.mu.Lock()
	if d.p != nil || (d.err != nil && time.Since(d.failed) < retryAfter) {
		defer d.mu.Unlock()
		return d.p, d.err
	}
	if d.trying == nil {
		done := make(chan struct{})
		d.trying = done
		go func() {
			p, err := oidc.NewProvider(withClient(context.Background()), issuer)
			d.mu.Lock()
			d.p, d.err, d.failed, d.trying = p, err, time.Now(), nil
			d.mu.Unlock()
			close(done)
		}()
	}
	trying := d.trying
	d.mu.Unlock()
	select {
	case <-trying:
		d.mu.Lock()
		defer d.mu.Unlock()
		return d.p, d.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (h *Hosted) client(ctx context.Context) (*oidc.Provider, *oauth2.Config, error) {
	p, err := h.provider.get(ctx, h.cfg.Issuer)
	if err != nil {
		return nil, nil, err
	}
	return p, &oauth2.Config{
		ClientID: h.cfg.ClientID, ClientSecret: h.cfg.ClientSecret, Endpoint: p.Endpoint(),
		RedirectURL: h.cfg.URL + CallbackPath, Scopes: []string{oidc.ScopeOpenID, "profile"},
	}, nil
}

func withClient(ctx context.Context) context.Context {
	return oidc.ClientContext(ctx, &http.Client{Timeout: 10 * time.Second})
}

func (h *Hosted) signInFailed(w http.ResponseWriter, status int, why string, err error) {
	log.Printf("sign-in: %s: %v", why, err)
	notice(w, status, "Sign-in did not work", "<p>"+html.EscapeString(why)+`</p><p><a href="/">Try again</a></p>`)
}

func (h *Hosted) login(w http.ResponseWriter, r *http.Request) {
	_, conf, err := h.client(r.Context())
	if err != nil {
		h.signInFailed(w, http.StatusBadGateway, "The identity provider did not answer.", err)
		return
	}
	a := attempt{State: secret(), Nonce: secret(), Verifier: oauth2.GenerateVerifier(), To: "/"}
	if to := returnTo(r.URL.Query().Get("to")); to != "" {
		a.To = to
	}
	raw, err := json.Marshal(a)
	if err != nil {
		h.signInFailed(w, http.StatusInternalServerError, "The server could not start the sign-in.", err)
		return
	}
	http.SetCookie(w, h.cookie("login", base64.RawURLEncoding.EncodeToString(raw), loginLife))
	http.Redirect(w, r, conf.AuthCodeURL(a.State, oidc.Nonce(a.Nonce), oauth2.S256ChallengeOption(a.Verifier)), http.StatusSeeOther)
}

func (h *Hosted) callback(w http.ResponseWriter, r *http.Request) {
	var a attempt
	c, err := r.Cookie(h.cookieName("login"))
	if err == nil {
		var raw []byte
		if raw, err = base64.RawURLEncoding.DecodeString(c.Value); err == nil {
			err = json.Unmarshal(raw, &a)
		}
	}
	http.SetCookie(w, h.cookie("login", "", 0))
	q := r.URL.Query()
	if err != nil || a.State == "" || a.Nonce == "" || !equal(q.Get("state"), a.State) {
		h.signInFailed(w, http.StatusBadRequest, "This sign-in was not started in this browser, or took too long.", err)
		return
	}
	if e := q.Get("error"); e != "" {
		h.signInFailed(w, http.StatusForbidden, "The identity provider refused the sign-in.", fmt.Errorf("%q", e))
		return
	}
	ctx := withClient(r.Context())
	p, conf, err := h.client(ctx)
	if err != nil {
		h.signInFailed(w, http.StatusBadGateway, "The identity provider did not answer.", err)
		return
	}
	// Anybody can get this far, and each one costs the provider a request.
	select {
	case h.asking <- struct{}{}:
		defer func() { <-h.asking }()
	case <-ctx.Done():
		return
	case <-time.After(askingWait):
		h.signInFailed(w, http.StatusServiceUnavailable, "Too many people are signing in at once.", errors.New("no place"))
		return
	}
	account, name, err := h.identify(ctx, p, conf, q.Get("code"), a)
	if err != nil {
		h.signInFailed(w, http.StatusBadGateway, "The identity provider's answer could not be verified.", err)
		return
	}
	if !slices.Contains(h.cfg.Accounts, account) {
		log.Printf("sign-in: refused account %q (%q)", account, name)
		as := ""
		if name != "" {
			as = " as <code>" + html.EscapeString(name) + "</code>"
		}
		notice(w, http.StatusForbidden, "This account has no access",
			"<p>You are signed in to the identity provider"+as+", account id <code>"+html.EscapeString(account)+"</code>. Whoever runs this server can add that id.</p>")
		return
	}
	if name, err = h.cfg.SignedIn(account, name); err != nil {
		h.signInFailed(w, http.StatusInternalServerError, "The server could not keep the sign-in.", err)
		return
	}
	id := secret()
	now := h.now()
	h.mu.Lock()
	for k, s := range h.sessions {
		if !now.Before(s.expires) {
			delete(h.sessions, k)
		}
	}
	h.sessions[sha256.Sum256([]byte(id))] = hostedSession{session{account: account, actor: name, csrf: secret()}, now.Add(sessionLife)}
	h.mu.Unlock()
	h.changed(session{account: account, actor: name}, "", []string{"sign-in"}, nil)
	http.SetCookie(w, h.cookie("session", id, sessionLife))
	to := returnTo(a.To)
	if to == "" {
		to = "/"
	}
	http.Redirect(w, r, to, http.StatusSeeOther)
}

// identify trades the code for the ID token and returns the account it
// names, and a name to show for it, "" when it has none. The access token that
// comes with it goes no further than here.
func (h *Hosted) identify(ctx context.Context, p *oidc.Provider, conf *oauth2.Config, code string, a attempt) (account, name string, err error) {
	t, err := conf.Exchange(ctx, code, oauth2.VerifierOption(a.Verifier))
	if err != nil {
		return "", "", err
	}
	raw, ok := t.Extra("id_token").(string)
	if !ok {
		return "", "", errors.New("no id_token in the answer")
	}
	id, err := p.Verifier(&oidc.Config{ClientID: h.cfg.ClientID}).Verify(ctx, raw)
	if err != nil {
		return "", "", err
	}
	if !equal(id.Nonce, a.Nonce) {
		return "", "", errors.New("the nonce is not the one sent")
	}
	var claims struct {
		Username string `json:"preferred_username"`
		Name     string `json:"name"`
	}
	if err := id.Claims(&claims); err != nil {
		return "", "", err
	}
	if id.Subject == "" {
		return "", "", errors.New("the id_token names no account")
	}
	return id.Subject, nameOf(id.Subject, claims.Name, claims.Username), nil
}

// nameOf is the first of the names that can be shown for an account. Its id
// is not one, and neither is an e-mail address, which some providers have as
// the name of a user, nor what the server calls an account without a name.
func nameOf(account string, names ...string) string {
	for _, n := range names {
		n = strings.Join(strings.Fields(strings.Map(func(r rune) rune {
			if taskroll.Visible(r) || unicode.IsSpace(r) {
				return r
			}
			return -1
		}, n)), " ")
		if n != account && !taskroll.Unnamed(n) && taskroll.CheckPersonName(n) == nil {
			return n
		}
	}
	return ""
}

// command runs one command for the holder of an access token.
func (h *Hosted) command(w http.ResponseWriter, r *http.Request) {
	refuse := func(status int, why string) { writeJSON(w, status, CommandReply{Error: why}) }
	raw, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	t, known := h.tokens.use(raw, h.now())
	if !ok || !known || !slices.Contains(h.cfg.Accounts, t.Account) {
		refuse(http.StatusUnauthorized, "no valid access token")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxCommand)
	var req CommandRequest
	if err := decode(r, &req); err != nil {
		refuse(http.StatusBadRequest, err.Error())
		return
	}
	// The name of now, not of when the token was made.
	name, err := h.cfg.Name(t.Account)
	if err != nil {
		log.Printf("command: %v", err)
		refuse(http.StatusInternalServerError, "the server could not read who you are")
		return
	}
	actor := cmp.Or(name, nameOf(t.Account, t.User), "unnamed account") + " (" + t.Name + ")"
	select {
	case h.running <- struct{}{}:
		defer func() { <-h.running }()
	case <-r.Context().Done():
		return
	}
	ran, err := h.cfg.Run(t.Account, actor, req)
	if ran.Write {
		h.audit.add(h.now(), auditEntry{Account: t.Account, Token: t.ID, Actor: actor, Via: "command", Project: ran.Project, Args: slices.Concat(req.Args, ran.Detail)}, err)
	}
	if err != nil {
		writeJSON(w, http.StatusUnprocessableEntity, CommandReply{Output: ran.Output, Error: err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, CommandReply{Output: ran.Output})
}

func (h *Hosted) listTokens(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, h.tokens.of(who(r).account))
}

func (h *Hosted) createToken(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name string `json:"name"`
	}
	if err := decode(r, &req); err != nil {
		fail(w, http.StatusBadRequest, err)
		return
	}
	s := who(r)
	raw, t, err := h.tokens.create(s.account, s.actor, req.Name, false, h.now())
	if err != nil {
		fail(w, http.StatusUnprocessableEntity, err)
		return
	}
	h.changed(s, "", []string{"token create", t.ID, t.Name}, nil)
	writeJSON(w, http.StatusOK, struct {
		TokenInfo
		Token string `json:"token"`
	}{t, raw})
}

func (h *Hosted) revokeToken(w http.ResponseWriter, r *http.Request) {
	s := who(r)
	t, err := h.tokens.revoke(s.account, r.PathValue("id"))
	if err != nil {
		fail(w, http.StatusUnprocessableEntity, err)
		return
	}
	h.changed(s, "", []string{"token revoke", t.ID, t.Name}, nil)
	writeJSON(w, http.StatusOK, t)
}
