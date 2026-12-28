package cli

import (
	"bytes"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"github.com/spf13/cobra"

	"github.com/hvish/taskroll"
	"github.com/hvish/taskroll/internal/web"
)

func serverCmd() *cobra.Command {
	var data, listen, secretFile string
	var c web.HostedConfig
	cmd := &cobra.Command{
		Use:   "server",
		Short: "Host a tracker for several people and machines",
		Long: "Serves the tracker in --data to browsers, which sign in with an OpenID Connect\n" +
			"provider, and to the commands, which bring an access token made on the board. It\n" +
			"speaks plain HTTP and belongs behind a proxy that adds HTTPS and passes the Host\n" +
			"header on. For one person's own machine, use serve instead.\n\n" +
			"Register " + web.CallbackPath + " under --url as the redirect address with the provider. Only\n" +
			"the accounts given get in, by the provider's own id for them; someone who is refused\n" +
			"is shown theirs. Create the tracker first, by running init in --data.\n\n" +
			"Back up --data as a whole: the tracker, the tokens' hashes and the log of changes.",
		Example: "  TRACKER server --url https://tasks.example.com --data /data \\\n" +
			"    --issuer https://git.example.com --client-id ID --client-secret-file /run/secrets/oidc \\\n" +
			"    --account 1",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			root, err := filepath.Abs(data)
			if err != nil {
				return err
			}
			// Never the config of a directory above, and never a tracker made
			// here on the fly: with the wrong directory mounted that would
			// look like every task being gone.
			if _, err := os.Stat(filepath.Join(root, taskroll.ConfigFile)); err != nil {
				return fmt.Errorf("no tracker in %s: run init there first (%w)", root, err)
			}
			_, cfg, err := taskroll.FindConfig(root)
			if err != nil {
				return err
			}
			if cfg.Server != "" {
				return fmt.Errorf("%s names a server; --data must hold the tracker itself", filepath.Join(root, taskroll.ConfigFile))
			}
			dir := filepath.Join(root, filepath.FromSlash(cfg.Dir))
			if c.URL, err = taskroll.ServerURL(c.URL); err != nil {
				return err
			}
			c.Open = func() (*taskroll.Project, error) {
				p, err := openAt(dir)
				if err == nil {
					p.Link = func(it taskroll.Item) string { return web.ItemURL(c.URL, it.ID) }
				}
				return p, err
			}
			p, err := c.Open()
			if err != nil {
				return err
			}
			if !p.Initialised() {
				return taskroll.ErrNotInitialised
			}
			if _, err := p.Load(); err != nil {
				return err
			}
			secret, err := os.ReadFile(secretFile)
			if err != nil {
				return err
			}
			c.ClientSecret = strings.TrimSpace(string(secret))
			c.State = filepath.Join(root, "server")
			c.Run = func(actor string, args []string) (string, bool, error) { return runServed(c.Open, actor, args) }
			srv, err := web.NewHosted(c)
			if err != nil {
				return err
			}
			ln, err := net.Listen("tcp", listen)
			if err != nil {
				return err
			}
			out{cmd.OutOrStdout()}.printf("taskroll for %s, listening on %s\n", c.URL, ln.Addr())
			ctx, stop := signal.NotifyContext(cmd.Context(), syscall.SIGINT, syscall.SIGTERM)
			defer stop()
			if err := srv.Serve(ctx, ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
				return err
			}
			return nil
		},
	}
	fl := cmd.Flags()
	fl.StringVar(&c.URL, "url", "", "the address people use, e.g. https://tasks.example.com (required)")
	fl.StringVar(&data, "data", "", "directory that holds the tracker, made with init (required)")
	fl.StringVar(&listen, "listen", "127.0.0.1:8080", "address to listen on")
	fl.StringVar(&c.Issuer, "issuer", "", "the OpenID Connect provider's issuer address (required)")
	fl.StringVar(&c.ClientID, "client-id", "", "this server's client id with the provider (required)")
	fl.StringVar(&secretFile, "client-secret-file", "", "file holding the client secret (required)")
	fl.StringSliceVar(&c.Accounts, "account", nil, "a provider account id that may sign in; repeat for more (required)")
	for _, f := range []string{"url", "data", "issuer", "client-id", "client-secret-file", "account"} {
		_ = cmd.MarkFlagRequired(f)
	}
	return cmd
}

// reads are the shared commands that change nothing, which the log of
// changes leaves out.
var reads = [][]string{{"whoami"}, {"list"}, {"show"}, {"velocity"}, {"burndown"}, {"epic", "list"}, {"config", "show"}}

// runServed runs one shared command inside the server, as actor. It reports
// whether the command is one that changes the tracker.
func runServed(open func() (*taskroll.Project, error), actor string, args []string) (output string, write bool, err error) {
	// Only a command's own name may come first: the program's flags, help
	// and completion are the client's business.
	if len(args) == 0 || !isShared(args[:min(len(args), 2)]) {
		return "", false, errors.New("the server does not run this command")
	}
	write = !slices.ContainsFunc(reads, func(r []string) bool {
		return len(args) >= len(r) && slices.Equal(args[:len(r)], r)
	})
	tr := &tracker{served: &served{open: open, actor: actor}}
	config := &cobra.Command{Use: "config", Args: cobra.NoArgs, RunE: groupRunE}
	config.AddCommand(tr.configShowCmd())
	program, group, _ := strings.Cut(hooks.Invocation, " ")
	root := &cobra.Command{Use: program, SilenceUsage: true, SilenceErrors: true}
	mount := root
	for _, g := range strings.Fields(group) {
		sub := &cobra.Command{Use: g}
		mount.AddCommand(sub)
		mount = sub
	}
	for _, c := range append(tr.shared(), config) {
		invocationIn(c)
		mount.AddCommand(c)
	}
	var buf bytes.Buffer
	root.SetOut(&buf)
	root.SetErr(&buf)
	root.SetIn(strings.NewReader(""))
	root.SetArgs(append(strings.Fields(group), args...))
	err = root.Execute()
	return buf.String(), write, err
}
