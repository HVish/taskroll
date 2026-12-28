// Package oidctest is an OpenID Connect provider for tests. It signs in
// whoever it is told to, without asking.
package oidctest

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"
)

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

// Provider is an OpenID Connect provider that signs in whoever it is told to.
type Provider struct {
	URL     string
	Subject string
	// Tamper changes the ID token's claims before it is signed.
	Tamper func(claims map[string]any)
	// Signer signs instead of key, for a token from somebody else.
	Signer *rsa.PrivateKey
	Asked  url.Values

	key *rsa.PrivateKey
}

// New starts a provider that knows one client, "taskroll-client".
func New(t *testing.T) *Provider {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	p := &Provider{key: key, Subject: "7"}
	b64 := base64.RawURLEncoding.EncodeToString
	mux := http.NewServeMux()
	mux.HandleFunc("GET /.well-known/openid-configuration", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, map[string]any{"issuer": p.URL, "authorization_endpoint": p.URL + "/authorize", "token_endpoint": p.URL + "/token",
			"jwks_uri": p.URL + "/keys", "id_token_signing_alg_values_supported": []string{"RS256"}})
	})
	mux.HandleFunc("GET /keys", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, map[string]any{"keys": []any{map[string]any{"kty": "RSA", "alg": "RS256", "use": "sig", "kid": "k",
			"n": b64(key.N.Bytes()), "e": b64(big.NewInt(int64(key.E)).Bytes())}}})
	})
	mux.HandleFunc("GET /authorize", func(w http.ResponseWriter, r *http.Request) {
		p.Asked = r.URL.Query()
		http.Redirect(w, r, p.Asked.Get("redirect_uri")+"?code=c&state="+url.QueryEscape(p.Asked.Get("state")), http.StatusFound)
	})
	mux.HandleFunc("POST /token", func(w http.ResponseWriter, r *http.Request) {
		sum := sha256.Sum256([]byte(r.FormValue("code_verifier")))
		if b64(sum[:]) != p.Asked.Get("code_challenge") || p.Asked.Get("code_challenge_method") != "S256" {
			http.Error(w, "pkce", http.StatusBadRequest)
			return
		}
		claims := map[string]any{"iss": p.URL, "aud": "taskroll-client", "sub": p.Subject, "nonce": p.Asked.Get("nonce"),
			"preferred_username": "robin", "iat": time.Now().Unix(), "exp": time.Now().Add(time.Hour).Unix()}
		if p.Tamper != nil {
			p.Tamper(claims)
		}
		signer := p.key
		if p.Signer != nil {
			signer = p.Signer
		}
		body, _ := json.Marshal(claims)
		signed := b64([]byte(`{"alg":"RS256","kid":"k"}`)) + "." + b64(body)
		digest := sha256.Sum256([]byte(signed))
		sig, _ := rsa.SignPKCS1v15(rand.Reader, signer, crypto.SHA256, digest[:])
		writeJSON(w, map[string]any{"access_token": "PROVIDER-ACCESS-TOKEN", "token_type": "bearer", "id_token": signed + "." + b64(sig)})
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	p.URL = srv.URL
	return p
}
