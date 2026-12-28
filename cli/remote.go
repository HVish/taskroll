package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"golang.org/x/term"

	"github.com/hvish/taskroll"
	"github.com/hvish/taskroll/internal/web"
)

// In a repository whose config names a server, a shared command is not run
// here: its arguments go to the server, which runs the same command on the
// tracker it holds and answers with what it printed. The rules, the flags a
// project's settings add and the help therefore exist once, on the server.

// maxReply bounds what is read back from a server.
const maxReply = 64 << 20

// serverHere is the server the working directory's config names, or "". A
// config that does not read is reported by the command that needs it.
func serverHere() string {
	wd, err := os.Getwd()
	if err != nil {
		return ""
	}
	_, cfg, err := taskroll.FindConfig(wd)
	if err != nil || cfg.Server == "" {
		return ""
	}
	origin, err := taskroll.ServerURL(cfg.Server)
	if err != nil {
		return ""
	}
	return origin
}

// onServer is why a command about files in the repository does not run.
func onServer(server string) error {
	return fmt.Errorf("this tracker is on %s, not in the repository, so this command does not apply here", server)
}

// localCommands run on this machine even when the tracker is on a server.
var localCommands = []string{"init", "login", "logout", "server", "serve"}

// sendTo makes c and its subcommands run on the server.
func sendTo(server string, c *cobra.Command, parents []string) {
	path := append(slices.Clone(parents), c.Name())
	if c.HasSubCommands() {
		for _, sub := range c.Commands() {
			sendTo(server, sub, path)
		}
		return
	}
	if slices.Contains(localCommands, path[0]) {
		return
	}
	if !isShared(path) {
		c.RunE = func(*cobra.Command, []string) error { return onServer(server) }
		return
	}
	// The flags are the server's to parse: they depend on its settings.
	c.DisableFlagParsing = true
	c.Args = cobra.ArbitraryArgs
	c.RunE = func(cmd *cobra.Command, args []string) error {
		args, err := inlineBody(path, args)
		if err != nil {
			return err
		}
		token, err := tokenFor(server)
		if err != nil {
			return err
		}
		output, err := send(cmd.Context(), server, token, append(slices.Clone(path), args...))
		_, _ = io.WriteString(cmd.OutOrStdout(), output)
		return err
	}
}

// isShared reports whether a server runs the command at path.
func isShared(path []string) bool {
	if slices.Equal(path, []string{"config", "show"}) {
		return true
	}
	return slices.ContainsFunc((&tracker{}).shared(), func(c *cobra.Command) bool { return c.Name() == path[0] })
}

// inlineBody replaces new's --body-file with the file's text, which only
// this machine can read.
func inlineBody(path, args []string) ([]string, error) {
	if path[0] != "new" {
		return args, nil
	}
	var out []string
	for i := 0; i < len(args); i++ {
		file, ok := strings.CutPrefix(args[i], "--body-file=")
		if args[i] == "--body-file" && i+1 < len(args) {
			i++
			file, ok = args[i], true
		}
		if !ok {
			out = append(out, args[i])
			continue
		}
		raw, err := os.ReadFile(file)
		if err != nil {
			return nil, err
		}
		out = append(out, "--body="+string(raw))
	}
	return out, nil
}

// client never follows a redirect: the token is for the server named, and a
// taskroll server has no reason to send a command elsewhere.
var client = &http.Client{
	Timeout:       60 * time.Second,
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

// send runs one command on the server and returns what it printed.
func send(ctx context.Context, server, token string, args []string) (string, error) {
	body, err := json.Marshal(web.CommandRequest{Args: args})
	if err != nil {
		return "", err
	}
	if ctx == nil {
		ctx = context.Background()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, server+web.CommandPath, bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	res, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("the task server did not answer; if this was a change, check with show before repeating it: %w", err)
	}
	defer func() { _ = res.Body.Close() }()
	var reply web.CommandReply
	decodeErr := json.NewDecoder(io.LimitReader(res.Body, maxReply)).Decode(&reply)
	switch {
	case res.StatusCode == http.StatusUnauthorized:
		return "", fmt.Errorf("%s does not accept this token (revoked, or for another server); sign in again with: %s", server, inv("login"))
	case decodeErr != nil:
		return "", fmt.Errorf("%s answered %s, not as a taskroll server does", server, res.Status)
	case reply.Error != "":
		return reply.Output, errors.New(reply.Error)
	case res.StatusCode != http.StatusOK:
		return "", fmt.Errorf("%s answered %s", server, res.Status)
	}
	return reply.Output, nil
}

// Tokens are kept per server, in a file only this user reads. A repository
// names its server, so a token must never go to a server it was not made
// for: one from the environment needs TASKROLL_SERVER to say which it is.
const (
	tokenEnv  = "TASKROLL_TOKEN"
	serverEnv = "TASKROLL_SERVER"
)

func tokensPath() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "taskroll", "tokens.json"), nil
}

func readTokens() (string, map[string]string, error) {
	path, err := tokensPath()
	if err != nil {
		return "", nil, err
	}
	tokens := map[string]string{}
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return path, tokens, nil
	}
	if err != nil {
		return "", nil, err
	}
	if err := json.Unmarshal(raw, &tokens); err != nil {
		return "", nil, fmt.Errorf("%s: %w", path, err)
	}
	return path, tokens, nil
}

func writeTokens(path string, tokens map[string]string) error {
	raw, err := json.MarshalIndent(tokens, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	return web.WriteSecret(path, append(raw, '\n'))
}

func tokenFor(server string) (string, error) {
	if t := strings.TrimSpace(os.Getenv(tokenEnv)); t != "" {
		origin, err := taskroll.ServerURL(os.Getenv(serverEnv))
		if err != nil || origin != server {
			return "", fmt.Errorf("%s is set, but %s does not name this repository's server, %s; the token is not sent", tokenEnv, serverEnv, server)
		}
		return t, nil
	}
	_, tokens, err := readTokens()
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
	if s := serverHere(); s != "" {
		return s, nil
	}
	return "", errors.New("this repository names no server; give its address")
}

func loginCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "login [server]",
		Short: "Keep a server's access token on this machine",
		Long: "Asks for an access token, checks it with the server and keeps it in this user's\n" +
			"configuration directory, readable by this user only. Create the token on the server's\n" +
			"board, under Access tokens. The token is read from the terminal or standard input,\n" +
			"never from an argument, which the shell would record.\n\n" +
			"Where nothing can be stored, set " + tokenEnv + ", and " + serverEnv + " to its server.",
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			server, err := serverArg(args)
			if err != nil {
				return err
			}
			token, err := askToken(cmd, server)
			if err != nil {
				return err
			}
			who, err := send(cmd.Context(), server, token, []string{"whoami"})
			if err != nil {
				return err
			}
			path, tokens, err := readTokens()
			if err != nil {
				return err
			}
			tokens[server] = token
			if err := writeTokens(path, tokens); err != nil {
				return err
			}
			out{cmd.OutOrStdout()}.printf("signed in to %s as %s\n", server, strings.TrimSpace(who))
			return nil
		},
	}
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
			path, tokens, err := readTokens()
			if err != nil {
				return err
			}
			if _, ok := tokens[server]; !ok {
				return fmt.Errorf("not signed in to %s", server)
			}
			delete(tokens, server)
			if err := writeTokens(path, tokens); err != nil {
				return err
			}
			out{cmd.OutOrStdout()}.printf("signed out of %s; revoke the token on its board if you no longer need it\n", server)
			return nil
		},
	}
}
