package web

import (
	"context"
	"crypto/sha256"
	"errors"
	"log"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"
)

// Signing a machine in (RFC 8252, with this server as the authorization
// server for its own access tokens): `taskroll login` opens ApprovePath with
// a port it listens on and a PKCE challenge. The person, signed in as for
// the board, approves; the browser takes a code to that port, always on
// their own machine; and the command trades it, with the verifier, for a
// token. The token exists only from that trade on.
//
// The answer names this server (RFC 9207), and the command refuses one that
// is not from the server it asked. Without that, a hostile server could send
// the browser on to this one and have the command hand it this one's code.

// ApprovePath is the page `taskroll login` opens.
const ApprovePath = "/approve"

// ExchangePath is where the command trades the code for its token.
const ExchangePath = "/api/v1/exchange"

// ExchangeRequest is that trade.
type ExchangeRequest struct {
	Code     string `json:"code"`
	Verifier string `json:"verifier"`
}

// ExchangeReply is the token, or why there is none.
type ExchangeReply struct {
	Token string `json:"token,omitempty"`
	Error string `json:"error,omitempty"`
}

// approvalLife is long enough for a redirect and no more.
const approvalLife = time.Minute

// maxApprovals bounds the approvals waiting, over all users, and
// maxPending those of one, so that nobody takes every place.
const (
	maxApprovals = 100
	maxPending   = 5
)

type approval struct {
	user                   int
	key                    string // the user's, which ends with their access
	actor, name, challenge string
	expires                time.Time
}

// challengeShape is a SHA-256 in base64url, state any plain token.
var (
	challengeShape = regexp.MustCompile(`^[A-Za-z0-9_-]{43}$`)
	stateShape     = regexp.MustCompile(`^[A-Za-z0-9_-]{16,128}$`)
)

func (h *Hosted) approve(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Port      int    `json:"port"`
		State     string `json:"state"`
		Challenge string `json:"challenge"`
		Name      string `json:"name"`
	}
	if err := decode(r, &req); err != nil {
		fail(w, http.StatusBadRequest, err)
		return
	}
	if req.Port < 1024 || req.Port > 65535 || !stateShape.MatchString(req.State) || !challengeShape.MatchString(req.Challenge) {
		fail(w, http.StatusUnprocessableEntity, errors.New("this address is incomplete; run taskroll login again"))
		return
	}
	if !tokenName.MatchString(req.Name) {
		fail(w, http.StatusUnprocessableEntity, errTokenName)
		return
	}
	s, code, now := who(r), secret(), h.now()
	h.mu.Lock()
	pending := 0
	for k, a := range h.approvals {
		if !now.Before(a.expires) {
			delete(h.approvals, k)
		} else if a.user == s.user {
			pending++
		}
	}
	full := len(h.approvals) >= maxApprovals || pending >= maxPending
	if !full {
		h.approvals[sha256.Sum256([]byte(code))] = approval{user: s.user, key: s.key, actor: s.actor, name: req.Name, challenge: req.Challenge, expires: now.Add(approvalLife)}
	}
	h.mu.Unlock()
	if full {
		fail(w, http.StatusTooManyRequests, errors.New("too many sign-ins at once; try again in a minute"))
		return
	}
	back := url.URL{Scheme: "http", Host: "127.0.0.1:" + strconv.Itoa(req.Port), Path: "/", RawQuery: url.Values{"code": {code}, "state": {req.State}, "iss": {h.cfg.URL}}.Encode()}
	writeJSON(w, http.StatusOK, map[string]string{"redirect": back.String()})
}

func (h *Hosted) exchange(w http.ResponseWriter, r *http.Request) {
	refuse := func(status int, why string) { writeJSON(w, status, ExchangeReply{Error: why}) }
	r.Body = http.MaxBytesReader(w, r.Body, 4<<10)
	var req ExchangeRequest
	if err := decode(r, &req); err != nil {
		refuse(http.StatusBadRequest, err.Error())
		return
	}
	key, now := sha256.Sum256([]byte(req.Code)), h.now()
	h.mu.Lock()
	a, ok := h.approvals[key]
	delete(h.approvals, key) // one try, right or wrong
	h.mu.Unlock()
	if !ok || !now.Before(a.expires) || !equal(oauth2.S256ChallengeFromVerifier(req.Verifier), a.challenge) {
		refuse(http.StatusUnauthorized, "this approval is not valid any more; run login again")
		return
	}
	_, ok, err := h.active(a.user, a.key)
	if err != nil {
		log.Printf("exchange: %v", err)
		refuse(http.StatusInternalServerError, "the server could not read who you are")
		return
	}
	if !ok {
		refuse(http.StatusUnauthorized, "this approval is not valid any more; run login again")
		return
	}
	raw, t, err := h.tokens.create(a.user, a.key, a.name, true, now)
	if err != nil {
		refuse(http.StatusUnprocessableEntity, err.Error())
		return
	}
	h.changed(session{user: a.user, actor: a.actor}, "", []string{"token create", t.ID, t.Name}, nil)
	writeJSON(w, http.StatusOK, ExchangeReply{Token: raw})
}

// CheckIssuer reports whether an OpenID Connect provider answers at issuer.
func CheckIssuer(ctx context.Context, issuer string) error {
	if err := issuerURL(issuer); err != nil {
		return err
	}
	_, err := oidc.NewProvider(withClient(ctx), issuer)
	return err
}
