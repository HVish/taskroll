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
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/spf13/cobra"

	"github.com/hvish/taskroll"
	"github.com/hvish/taskroll/internal/web"
)

// In a repository whose config names a server, a shared command is not run
// here: its arguments go to the server, which runs the same command on the
// tracker it holds and answers with what it printed. The rules, the flags a
// project's settings add and the help therefore exist once, on the server.

// maxReply bounds what is read back from a server.
const maxReply = 64 << 20

// serverHere is the working directory's config when it names a server, or an
// empty one. A config that does not read is reported by the command that
// needs it.
func serverHere() taskroll.Config {
	wd, err := os.Getwd()
	if err != nil {
		return taskroll.Config{}
	}
	_, cfg, err := taskroll.FindConfig(wd)
	if err != nil || cfg.Server == "" {
		return taskroll.Config{}
	}
	if cfg.Server, err = taskroll.ServerURL(cfg.Server); err != nil {
		return taskroll.Config{}
	}
	return cfg
}

// onServer is why a command about files in the repository does not run.
func onServer(server string) error {
	return fmt.Errorf("this tracker is on %s, not in the repository, so this command does not apply here", server)
}

// localCommands run on this machine even when the tracker is on a server.
var localCommands = []string{"init", "login", "logout", "server", "serve"}

// sendTo makes c and its subcommands run on the server.
func sendTo(here taskroll.Config, c *cobra.Command, parents []string) {
	path := append(slices.Clone(parents), c.Name())
	if c.HasSubCommands() {
		for _, sub := range c.Commands() {
			sendTo(here, sub, path)
		}
		return
	}
	if slices.Contains(localCommands, path[0]) {
		return
	}
	if !isShared(path) {
		c.RunE = func(*cobra.Command, []string) error { return onServer(here.Server) }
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
		token, err := tokenFor(here.Server)
		if err != nil {
			return err
		}
		output, err := send(cmd.Context(), here.Server, token, web.CommandRequest{
			Args: append(slices.Clone(path), args...), Project: here.Project, Component: here.Component,
		})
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
func send(ctx context.Context, server, token string, command web.CommandRequest) (string, error) {
	body, err := json.Marshal(command)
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
		return "", fmt.Errorf("%s answered %s, not as a taskroll server does", server, clean(res.Status))
	case reply.Error != "":
		return clean(reply.Output), errors.New(clean(reply.Error))
	case res.StatusCode != http.StatusOK:
		return "", fmt.Errorf("%s answered %s", server, clean(res.Status))
	}
	return clean(reply.Output), nil
}

// clean drops the control characters from a server's text but for newlines
// and tabs, so that nothing somebody wrote into a task can drive the
// terminal it is read in.
func clean(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) && r != '\n' && r != '\t' {
			return -1
		}
		return r
	}, s)
}
