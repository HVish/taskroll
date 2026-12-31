package web

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sync"
	"syscall"
	"time"
)

// A hosted server's own state, beside the tracker: the access tokens and the
// log of changes. The records say who created and closed an item; the log
// adds every other change, which in a repository the git history would show.

// TokenInfo is an access token as its owner sees it: everything but itself.
type TokenInfo struct {
	ID      string     `json:"id"`
	Name    string     `json:"name"`
	Created time.Time  `json:"created"`
	Used    *time.Time `json:"used,omitempty"` // to the hour
}

// token is a stored one. The secret itself is never stored; it is random and
// long, so a plain hash cannot be guessed back.
type token struct {
	TokenInfo
	Hash string `json:"hash"`
	User int    `json:"user_id"`
	// Account is whose token it was in earlier releases: what the provider
	// calls them. openTokens replaces it.
	Account string `json:"account,omitempty"`
}

// tokenPrefix lets a secret scanner, and a person, recognise one.
const tokenPrefix = "taskroll_"

const maxTokens = 50

var tokenName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._ -]{0,38}[A-Za-z0-9]$|^[A-Za-z0-9]$`)

var errTokenName = errors.New("name the token after where it is used, in 1 to 40 letters, digits, spaces, dots, dashes or underscores")

type tokenStore struct {
	path string
	mu   sync.Mutex
	all  []token
}

// openTokens reads the tokens. Those of an earlier release go by what the
// identity provider called somebody, and owner says which user that is. They are
// all rewritten at once, and one of nobody is dropped: later, with another
// provider, the same id could be somebody else.
func openTokens(dir string, owner func(subject string) (int, error)) (*tokenStore, error) {
	s := &tokenStore{path: filepath.Join(dir, "tokens.json")}
	raw, err := os.ReadFile(s.path)
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(raw, &s.all); err != nil {
		return nil, fmt.Errorf("%s: %w", s.path, err)
	}
	if !slices.ContainsFunc(s.all, func(t token) bool { return t.User == 0 }) {
		return s, nil
	}
	next := []token{}
	for _, t := range s.all {
		if t.User == 0 {
			if t.User, err = owner(t.Account); err != nil {
				return nil, err
			}
			t.Account = ""
		}
		if t.User != 0 {
			next = append(next, t)
		}
	}
	if err := s.save(next); err != nil {
		return nil, err
	}
	return s, nil
}

// save writes next and, only once it is on disk, makes it current.
func (s *tokenStore) save(next []token) error {
	raw, err := json.MarshalIndent(next, "", "  ")
	if err != nil {
		return err
	}
	if err := WriteSecret(s.path, append(raw, '\n')); err != nil {
		return err
	}
	s.all = next
	return nil
}

func hashOf(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}

// use finds the token raw is and notes when it was used.
func (s *tokenStore) use(raw string, now time.Time) (token, bool) {
	hash := hashOf(raw)
	s.mu.Lock()
	defer s.mu.Unlock()
	i := slices.IndexFunc(s.all, func(t token) bool { return equal(t.Hash, hash) })
	if i < 0 {
		return token{}, false
	}
	t := s.all[i]
	if hour := now.UTC().Truncate(time.Hour); t.Used == nil || t.Used.Before(hour) {
		t.Used = &hour
		next := slices.Clone(s.all)
		next[i] = t
		if err := s.save(next); err != nil {
			log.Printf("tokens: %v", err) // the time of use is not worth refusing over
		}
	}
	return t, true
}

func (s *tokenStore) of(user int) []TokenInfo {
	s.mu.Lock()
	defer s.mu.Unlock()
	list := []TokenInfo{}
	for _, t := range s.all {
		if t.User == user {
			list = append(list, t.TokenInfo)
		}
	}
	return list
}

// create makes a token. With replace, it takes the place of the user's
// token of the same name, which stops working.
func (s *tokenStore) create(user int, name string, replace bool, now time.Time) (string, TokenInfo, error) {
	if !tokenName.MatchString(name) {
		return "", TokenInfo{}, errTokenName
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	var next []token
	for _, t := range s.all {
		if t.User == user && t.Name == name && replace {
			continue
		}
		next = append(next, t)
		if t.User != user {
			continue
		}
		if t.Name == name {
			return "", TokenInfo{}, fmt.Errorf("you already have a token named %q; revoke it first or choose another name", name)
		}
		n++
	}
	if n >= maxTokens {
		return "", TokenInfo{}, fmt.Errorf("you have %d tokens; revoke one first", n)
	}
	raw := tokenPrefix + secret()
	t := token{TokenInfo: TokenInfo{ID: secret()[:12], Name: name, Created: now.UTC().Truncate(time.Second)}, Hash: hashOf(raw), User: user}
	if err := s.save(append(next, t)); err != nil {
		return "", TokenInfo{}, err
	}
	return raw, t.TokenInfo, nil
}

func (s *tokenStore) revoke(user int, id string) (TokenInfo, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := slices.IndexFunc(s.all, func(t token) bool { return t.User == user && t.ID == id })
	if i < 0 {
		return TokenInfo{}, errors.New("no such token")
	}
	t := s.all[i].TokenInfo
	return t, s.save(slices.Delete(slices.Clone(s.all), i, i+1))
}

// WriteSecret replaces path with data in one step, readable by this user
// only from the first byte.
func WriteSecret(path string, data []byte) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".taskroll-*.tmp") // made with mode 0600
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(f.Name()) }() // a no-op once the rename succeeds
	_, err = f.Write(data)
	if err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

// auditLog is the append-only log of changes, one JSON object per line.
type auditLog struct {
	mu sync.Mutex
	f  *os.File
}

// auditEntry is one change. User is the server's number for whoever made it,
// which stays when a name does not. Entries of earlier releases have account in
// its place, what the provider called them.
type auditEntry struct {
	At      string   `json:"at"`
	User    int      `json:"user,omitempty"`
	Token   string   `json:"token,omitempty"` // the access token's id
	Actor   string   `json:"actor"`
	Via     string   `json:"via"` // board, command or server
	Project string   `json:"project,omitempty"`
	Args    []string `json:"args"`
	Error   string   `json:"error,omitempty"` // why it was refused
}

// lockState makes this the only server on a state directory. A second one
// would hold its own copy of the tokens, accept one revoked on the first and
// write it back. The kernel drops the lock with the process.
func lockState(dir string) (func(), error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(filepath.Join(dir, "lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("another server is using %s: %w", dir, err)
	}
	return func() { _ = f.Close() }, nil
}

func openAudit(dir string) (*auditLog, error) {
	f, err := os.OpenFile(filepath.Join(dir, "audit.jsonl"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return nil, err
	}
	return &auditLog{f: f}, nil
}

// Note adds a line to the log in a state directory for something done where the
// server's data is. The server may be running: a line is written at once.
func Note(dir string, args []string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	l, err := openAudit(dir)
	if err != nil {
		return err
	}
	defer func() { _ = l.f.Close() }()
	l.add(time.Now(), auditEntry{Actor: "server", Via: "server", Args: args}, nil)
	return nil
}

// add writes an entry. The change it describes is already made, so a failure
// is reported in the server's own log rather than to whoever made it.
func (l *auditLog) add(at time.Time, e auditEntry, failed error) {
	e.At = at.UTC().Format(time.RFC3339)
	if failed != nil {
		e.Error = failed.Error()
	}
	raw, err := json.Marshal(e)
	if err == nil {
		l.mu.Lock()
		_, err = l.f.Write(append(raw, '\n'))
		l.mu.Unlock()
	}
	if err != nil {
		log.Printf("audit: %v", err)
	}
}
