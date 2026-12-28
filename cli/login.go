package cli

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"golang.org/x/oauth2"
	"golang.org/x/term"

	"github.com/hvish/taskroll"
	"github.com/hvish/taskroll/internal/web"
)

// Tokens are kept per server, in a file only this user reads. A repository
// names its server, so a token must never go to a server it was not made
// for: one from the environment needs TASKROLL_SERVER to say which it is.
const (
	tokenEnv   = "TASKROLL_TOKEN"
	serverEnv  = "TASKROLL_SERVER"
	tokensFile = "tokens.json"
)

// loginWait is how long login waits for the browser.
const loginWait = 5 * time.Minute

func readTokens() (map[string]string, error) {
	tokens := map[string]string{}
	return tokens, readHome(tokensFile, &tokens)
}

func tokenFor(server string) (string, error) {
	if t := strings.TrimSpace(os.Getenv(tokenEnv)); t != "" {
		origin, err := taskroll.ServerURL(os.Getenv(serverEnv))
		if err != nil || origin != server {
			return "", fmt.Errorf("%s is set, but %s does not name this repository's server, %s; the token is not sent", tokenEnv, serverEnv, server)
		}
		return t, nil
	}
	tokens, err := readTokens()
	if err != nil {
		return "", err
	}
	if t := tokens[server]; t != "" {
		return t, nil
	}
	return "", fmt.Errorf("not signed in to %s; run: %s", server, inv("login"))
}

// serverArg is the server a command names, or the one this repository does.
func serverArg(args []string) (string, error) {
	if len(args) == 1 {
		return taskroll.ServerURL(args[0])
	}
	if s := serverHere().Server; s != "" {
		return s, nil
	}
	return "", errors.New("this repository names no server; give its address")
}

func loginCmd() *cobra.Command {
	var name string
	var paste, noBrowser bool
	cmd := &cobra.Command{
		Use:   "login [server]",
		Short: "Sign this machine in to a taskroll server",
		Long: "Opens the server in the browser, where you sign in and approve this machine. It then\n" +
			"gets an access token of its own, named after it, which you can revoke on the server's\n" +
			"board, under Access tokens. The token is kept in ~/.taskroll (or " + homeEnv + "),\n" +
			"readable by this user only.\n\n" +
			"Without a browser on this machine, create a token on the board and use --paste, or\n" +
			"give it on standard input. It is never read from an argument, which the shell would\n" +
			"record. Where nothing can be stored, set " + tokenEnv + ", and " + serverEnv + " to its\n" +
			"server.",
		Example: "  TRACKER login\n  TRACKER login https://tasks.example.com --name build-agent\n  TRACKER login --paste",
		Args:    cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			server, err := serverArg(args)
			if err != nil {
				return err
			}
			tokens, err := readTokens() // before a token is made that could not be kept
			if err != nil {
				return err
			}
			in, isFile := cmd.InOrStdin().(*os.File)
			var token string
			if terminal := isFile && term.IsTerminal(int(in.Fd())); paste || (!terminal && !noBrowser) {
				token, err = askToken(cmd, server)
			} else {
				token, err = browserLogin(cmd, server, name, !noBrowser)
			}
			if err != nil {
				return err
			}
			who, err := send(cmd.Context(), server, token, web.CommandRequest{Args: []string{"whoami"}})
			if err != nil {
				return err
			}
			tokens[server] = token
			if _, err := writeHomeJSON(tokensFile, tokens); err != nil {
				return err
			}
			out{cmd.OutOrStdout()}.printf("signed in to %s as %s\n", server, strings.TrimSpace(who))
			return nil
		},
	}
	fl := cmd.Flags()
	fl.StringVar(&name, "name", machineName(), "what to call this machine; recorded with every change it makes")
	fl.BoolVar(&paste, "paste", false, "ask for a token made on the board instead of opening the browser")
	fl.BoolVar(&noBrowser, "no-browser", false, "print the address to open instead of opening it; it must be opened on this machine")
	cmd.MarkFlagsMutuallyExclusive("paste", "no-browser")
	return cmd
}

var notInName = regexp.MustCompile(`[^A-Za-z0-9._ -]+`)

// machineName is the host name, as a token may be called.
func machineName() string {
	host, _ := os.Hostname()
	host = strings.TrimSuffix(host, ".local")
	host = notInName.ReplaceAllString(host, "-")
	host = strings.Trim(host[:min(len(host), 40)], ". _-")
	if host == "" {
		return "machine"
	}
	return host
}

// browserLogin has the browser approve this machine (RFC 8252). The server
// sends the browser back to a port of this machine with a code, which is
// worth nothing without the verifier that never left this process; the
// token itself never passes through the browser.
func browserLogin(cmd *cobra.Command, server, name string, open bool) (string, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", err
	}
	defer func() { _ = ln.Close() }()
	verifier, state := oauth2.GenerateVerifier(), rand.Text()
	type answer struct{ code, from string }
	answers := make(chan answer, 1)
	srv := &http.Server{ReadHeaderTimeout: 5 * time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Referrer-Policy", "no-referrer")
		if r.Method != http.MethodGet || r.URL.Path != "/" || q.Get("code") == "" || subtle.ConstantTimeCompare([]byte(q.Get("state")), []byte(state)) != 1 {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if q.Get("iss") == server {
			_, _ = io.WriteString(w, "This machine is approved. Close this page and go back to the terminal.\n")
		} else {
			w.WriteHeader(http.StatusForbidden)
			_, _ = io.WriteString(w, "This approval is from another server than the one asked. It was not used.\n")
		}
		select {
		case answers <- answer{q.Get("code"), q.Get("iss")}:
		default: // a reload; the first one counts
		}
	})}
	go func() { _ = srv.Serve(ln) }()
	defer func() {
		grace, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		_ = srv.Shutdown(grace) // lets the page above reach the browser
	}()

	q := url.Values{"port": {strconv.Itoa(ln.Addr().(*net.TCPAddr).Port)}, "state": {state}, "challenge": {oauth2.S256ChallengeFromVerifier(verifier)}, "name": {name}}
	address := server + web.ApprovePath + "?" + q.Encode()
	e := out{cmd.ErrOrStderr()}
	if !open || openBrowser(address) != nil {
		e.printf("Open this address on this machine to approve it:\n\n  %s\n\n", address)
	} else {
		e.printf("Approve this machine in the browser. If it did not open, use this address:\n\n  %s\n\n", address)
	}
	ctx := cmd.Context()
	if ctx == nil {
		ctx = context.Background()
	}
	ctx, cancel := context.WithTimeout(ctx, loginWait)
	defer cancel()
	select {
	case a := <-answers:
		// Another server's code must not go to this one, which could trade
		// it there: whoever wrote this repository's config chose this one.
		if a.from != server {
			return "", fmt.Errorf("%s passed the sign-in on to %q; do not trust it, and check %s in this repository", server, clean(a.from), taskroll.ConfigFile)
		}
		return exchange(ctx, server, a.code, verifier)
	case <-ctx.Done():
		return "", errors.New("nobody approved this machine in time; run login again")
	}
}

func exchange(ctx context.Context, server, code, verifier string) (string, error) {
	body, err := json.Marshal(web.ExchangeRequest{Code: code, Verifier: verifier})
	if err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, server+web.ExchangePath, bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer func() { _ = res.Body.Close() }()
	var reply web.ExchangeReply
	if err := json.NewDecoder(io.LimitReader(res.Body, 64<<10)).Decode(&reply); err != nil {
		return "", fmt.Errorf("%s answered %s, not as a taskroll server does", server, clean(res.Status))
	}
	if reply.Error != "" || reply.Token == "" {
		return "", fmt.Errorf("%s did not sign this machine in: %s", server, clean(reply.Error))
	}
	return reply.Token, nil
}

func openBrowser(address string) error {
	name := "xdg-open"
	if runtime.GOOS == "darwin" {
		name = "open"
	}
	return exec.Command(name, address).Run()
}

func askToken(cmd *cobra.Command, server string) (string, error) {
	var raw []byte
	var err error
	if in, ok := cmd.InOrStdin().(*os.File); ok && term.IsTerminal(int(in.Fd())) {
		e := out{cmd.ErrOrStderr()}
		e.printf("Create an access token at %s (Access tokens), then paste it here.\nToken: ", server)
		raw, err = term.ReadPassword(int(in.Fd()))
		e.line("")
	} else {
		raw, err = io.ReadAll(io.LimitReader(cmd.InOrStdin(), 4<<10))
	}
	if err != nil {
		return "", err
	}
	token := strings.TrimSpace(string(raw))
	if token == "" || strings.ContainsAny(token, " \t\r\n") {
		return "", errors.New("that is not an access token")
	}
	return token, nil
}

func logoutCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "logout [server]",
		Short: "Forget a server's access token on this machine",
		Long:  "Removes the token from this machine. It stays valid until you revoke it on the server's\nboard, under Access tokens.",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			server, err := serverArg(args)
			if err != nil {
				return err
			}
			tokens, err := readTokens()
			if err != nil {
				return err
			}
			if _, ok := tokens[server]; !ok {
				return fmt.Errorf("not signed in to %s", server)
			}
			delete(tokens, server)
			if _, err := writeHomeJSON(tokensFile, tokens); err != nil {
				return err
			}
			out{cmd.OutOrStdout()}.printf("signed out of %s; revoke the token on its board if you no longer need it\n", server)
			return nil
		},
	}
}
