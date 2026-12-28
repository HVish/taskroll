package cli

import (
	"bufio"
	"bytes"
	"context"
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
	"golang.org/x/term"

	"github.com/hvish/taskroll"
	"github.com/hvish/taskroll/internal/db"
	"github.com/hvish/taskroll/internal/web"
)

// serverFile and secretFile hold a server's settings in home. The secret has
// a file of its own, so the settings can be shown and shared.
const (
	serverFile = "server.json"
	secretFile = "client-secret"
)

// serverSettings is what server.json holds. A flag overrides its setting for
// one run.
type serverSettings struct {
	URL    string        `json:"url"`
	Listen string        `json:"listen"`
	Data   string        `json:"data"`
	Login  loginSettings `json:"login"`
}

// loginSettings name the OpenID Connect provider, and who gets in.
type loginSettings struct {
	Issuer           string   `json:"issuer"`
	ClientID         string   `json:"client_id"`
	ClientSecretFile string   `json:"client_secret_file"`
	Accounts         []string `json:"accounts"`
}

func readServerSettings() (serverSettings, error) {
	var s serverSettings
	if err := readHome(serverFile, &s); err != nil {
		return s, err
	}
	if s.Listen == "" {
		s.Listen = "127.0.0.1:8080"
	}
	return s, nil
}

// serverFlags registers a flag per setting. Its defaults are empty: what a
// flag leaves out comes from server.json.
func serverFlags(cmd *cobra.Command, f *serverSettings) {
	fl := cmd.Flags()
	fl.StringVar(&f.URL, "url", "", "the address people use, e.g. https://tasks.example.com")
	fl.StringVar(&f.Data, "data", "", "directory that holds the database")
	fl.StringVar(&f.Listen, "listen", "", "address to listen on (default 127.0.0.1:8080)")
	fl.StringVar(&f.Login.Issuer, "issuer", "", "the OpenID Connect provider's issuer address")
	fl.StringVar(&f.Login.ClientID, "client-id", "", "this server's client id with the provider")
	fl.StringVar(&f.Login.ClientSecretFile, "client-secret-file", "", "file holding the client secret")
	fl.StringSliceVar(&f.Login.Accounts, "account", nil, "a provider account id that may sign in; repeat for more")
}

// with returns s with every setting f gives in place of its own.
func (s serverSettings) with(f serverSettings) serverSettings {
	for _, p := range []struct {
		to   *string
		from string
	}{
		{&s.URL, f.URL}, {&s.Listen, f.Listen}, {&s.Data, f.Data}, {&s.Login.Issuer, f.Login.Issuer},
		{&s.Login.ClientID, f.Login.ClientID}, {&s.Login.ClientSecretFile, f.Login.ClientSecretFile},
	} {
		if p.from != "" {
			*p.to = p.from
		}
	}
	if f.Login.Accounts != nil {
		s.Login.Accounts = f.Login.Accounts
	}
	return s
}

func serverCmd() *cobra.Command {
	var flags serverSettings
	cmd := &cobra.Command{
		Use:   "server",
		Short: "Host a tracker for several people and machines",
		Long: "Serves a tracker to browsers, which sign in with an OpenID Connect provider, and to\n" +
			"the commands, which bring an access token. It speaks plain HTTP and belongs behind a\n" +
			"proxy that adds HTTPS and passes the Host header on. For one person's own machine,\n" +
			"use serve instead.\n\n" +
			"Its settings are in ~/.taskroll/server.json (or under " + homeEnv + "), which\n" +
			"server setup writes; a flag overrides one for this run, and flags alone are enough.\n" +
			"Only the accounts listed get in, by the provider's own id for them; someone who is\n" +
			"refused is shown theirs.\n\n" +
			"The tasks are in " + db.FileName + " in the data directory, beside the tokens' hashes and the\n" +
			"log of changes. Back up all of it, the database with SQLite's own backup rather than a\n" +
			"copy of a file that may be in the middle of a write.",
		Example: "  TRACKER server setup\n  TRACKER server\n  TRACKER server --listen :8080",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			s, err := readServerSettings()
			if err != nil {
				return err
			}
			return runServer(cmd, s.with(flags))
		},
	}
	serverFlags(cmd, &flags)
	cmd.AddCommand(serverSetupCmd(), serverImportCmd(), serverExportCmd())
	return cmd
}

func runServer(cmd *cobra.Command, s serverSettings) error {
	for _, need := range [][2]string{{"url", s.URL}, {"data", s.Data}, {"issuer", s.Login.Issuer}, {"client-id", s.Login.ClientID}, {"client-secret-file", s.Login.ClientSecretFile}} {
		if need[1] == "" {
			return fmt.Errorf("no --%s given or set; run: %s", need[0], inv("server setup"))
		}
	}
	root, err := filepath.Abs(s.Data)
	if err != nil {
		return err
	}
	origin, err := taskroll.ServerURL(s.URL)
	if err != nil {
		return err
	}
	store, err := openDB(root)
	if err != nil {
		return err
	}
	defer func() { _ = store.Close() }()
	keys, err := store.Keys()
	if err != nil {
		return err
	}
	if len(keys) != 1 {
		return fmt.Errorf("%s holds %d projects; this release serves one", filepath.Join(root, db.FileName), len(keys))
	}
	open := func() (*taskroll.Project, error) {
		p, err := store.Project(keys[0])
		if err == nil {
			p.Link = func(it taskroll.Item) string { return web.ItemURL(origin, it.ID) }
		}
		return p, err
	}
	p, err := open()
	if err != nil {
		return err
	}
	if _, err := p.Load(); err != nil {
		return err
	}
	secret, err := os.ReadFile(s.Login.ClientSecretFile)
	if err != nil {
		return err
	}
	srv, err := web.NewHosted(web.HostedConfig{
		URL: origin, Issuer: s.Login.Issuer, ClientID: s.Login.ClientID, ClientSecret: strings.TrimSpace(string(secret)),
		Accounts: s.Login.Accounts, State: filepath.Join(root, "server"), Open: open,
		Run: func(actor string, args []string) (string, bool, error) { return runServed(open, actor, args) },
	})
	if err != nil {
		return err
	}
	defer srv.Close()
	ln, err := net.Listen("tcp", s.Listen)
	if err != nil {
		return err
	}
	if len(s.Login.Accounts) == 0 {
		warn(os.Stderr, "no account may sign in yet: sign in once to see your id, then run %s", inv("server setup --account ID"))
	}
	out{cmd.OutOrStdout()}.printf("taskroll for %s, listening on %s\n", origin, ln.Addr())
	ctx, stop := signal.NotifyContext(cmd.Context(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	if err := srv.Serve(ctx, ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

// openDB opens the database in a data directory, and says how to get one.
func openDB(dir string) (*db.DB, error) {
	d, err := db.Open(dir)
	if errors.Is(err, db.ErrNone) {
		return nil, fmt.Errorf("%w: make one with %s, or from a tracker's files with %s", err, inv("server setup"), inv("server import"))
	}
	return d, err
}

// dataDir is the data directory a command works on: the flag's, else the
// settings'.
func dataDir(flag string) (string, error) {
	if flag == "" {
		s, err := readServerSettings()
		if err != nil {
			return "", err
		}
		flag = s.Data
	}
	if flag == "" {
		return "", fmt.Errorf("no --data given or set; run: %s", inv("server setup"))
	}
	return filepath.Abs(flag)
}

func serverImportCmd() *cobra.Command {
	var data string
	cmd := &cobra.Command{
		Use:   "import KEY DIR",
		Short: "Copy a tracker's files into the server's database as a project",
		Long: "Copies the tracker directory DIR (the one with taskroll.json) into a new project named\n" +
			"KEY, and makes the database if there is none. Every item keeps its id. The copy is read\n" +
			"back and compared before it is kept; DIR is not changed. Its README.md is not copied.",
		Example: "  TRACKER server import SHOP docs/tasks",
		Args:    cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			root, err := dataDir(data)
			if err != nil {
				return err
			}
			// Nothing is made for an import that cannot work.
			if err := db.CheckKey(args[0]); err != nil {
				return err
			}
			if p, err := openAt(args[1]); err != nil {
				return err
			} else if !p.Initialised() {
				return fmt.Errorf("%s holds no tracker", args[1])
			}
			d, err := db.Open(root)
			if errors.Is(err, db.ErrNone) {
				if err := os.MkdirAll(root, 0o700); err != nil {
					return err
				}
				d, err = db.Create(root)
			}
			if err != nil {
				return err
			}
			defer func() { _ = d.Close() }()
			n, err := d.Import(args[0], args[1])
			if err != nil {
				return err
			}
			out{cmd.OutOrStdout()}.printf("imported %d item(s) as %s into %s\n", n, args[0], filepath.Join(root, db.FileName))
			return nil
		},
	}
	cmd.Flags().StringVar(&data, "data", "", "the server's data directory; default the one set up")
	return cmd
}

func serverExportCmd() *cobra.Command {
	var data string
	cmd := &cobra.Command{
		Use:   "export KEY DIR",
		Short: "Write a project as a tracker's files",
		Long: "Writes the project KEY to the new directory DIR as a repository keeps a tracker: the\n" +
			"records, the archive, the settings and the generated markdown. The server may be running.",
		Example: "  TRACKER server export SHOP docs/tasks",
		Args:    cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			root, err := dataDir(data)
			if err != nil {
				return err
			}
			d, err := openDB(root)
			if err != nil {
				return err
			}
			defer func() { _ = d.Close() }()
			if err := d.Export(args[0], args[1]); err != nil {
				return err
			}
			out{cmd.OutOrStdout()}.printf("exported %s to %s\n", args[0], args[1])
			return nil
		},
	}
	cmd.Flags().StringVar(&data, "data", "", "the server's data directory; default the one set up")
	return cmd
}

func serverSetupCmd() *cobra.Command {
	var flags serverSettings
	var project string
	cmd := &cobra.Command{
		Use:   "setup",
		Short: "Write this machine's server settings, and the database if there is none",
		Long: "Asks for what is missing, checks the OpenID Connect provider, and writes\n" +
			"~/.taskroll/server.json (or under " + homeEnv + "). Run it again to change a setting:\n" +
			"Enter keeps the value shown, and a flag sets one without asking for it. The client\n" +
			"secret goes into a file of its own; only the machine that runs the server needs it.\n\n" +
			"Any provider that speaks OpenID Connect works. Register " + web.CallbackPath + " under the\n" +
			"server's address with it as the redirect address.",
		Example: "  TRACKER server setup\n" +
			"  TRACKER server setup --account 1 --account 7\n" +
			"  TRACKER server setup --url https://tasks.example.com --issuer https://id.example.com \\\n" +
			"    --client-id taskroll --client-secret-file secret.txt --account 1",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			s, err := readServerSettings()
			if err != nil {
				return err
			}
			return setUpServer(cmd, s.with(flags), project)
		},
	}
	serverFlags(cmd, &flags)
	cmd.Flags().StringVar(&project, "project", "", "key of the first project, for a new database, e.g. SHOP")
	return cmd
}

func setUpServer(cmd *cobra.Command, s serverSettings, project string) error {
	in, isFile := cmd.InOrStdin().(*os.File)
	terminal := isFile && term.IsTerminal(int(in.Fd()))
	e, given := out{cmd.ErrOrStderr()}, cmd.Flags().Changed
	lines := bufio.NewReader(cmd.InOrStdin())
	if s.Data == "" {
		dir, err := homeFile("data")
		if err != nil {
			return err
		}
		s.Data = dir
	}
	// With any flag given, or nobody to ask, only what has no value is
	// missing; otherwise every setting is offered with its value.
	asking := terminal && cmd.Flags().NFlag() == 0
	for _, q := range []struct {
		flag, ask string
		to        *string
	}{
		{"url", "Address people will use, e.g. https://tasks.example.com", &s.URL},
		{"issuer", "OpenID Connect issuer, e.g. https://id.example.com", &s.Login.Issuer},
		{"client-id", "Client id", &s.Login.ClientID},
		{"data", "Directory for the database", &s.Data},
	} {
		if given(q.flag) || (*q.to != "" && !asking) {
			continue
		}
		if !terminal {
			return fmt.Errorf("give --%s: there is no terminal to ask on", q.flag)
		}
		if *q.to != "" {
			e.printf("%s [%s]: ", q.ask, *q.to)
		} else {
			e.printf("%s: ", q.ask)
		}
		line, err := lines.ReadString('\n')
		if err != nil {
			return err
		}
		if line = strings.TrimSpace(line); line != "" {
			*q.to = line
		}
	}
	var err error
	if s.URL, err = taskroll.ServerURL(s.URL); err != nil {
		return err
	}
	if s.Data, err = filepath.Abs(s.Data); err != nil {
		return err
	}
	_, err = os.Stat(filepath.Join(s.Data, db.FileName))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	fresh := err != nil
	if fresh {
		if project == "" {
			if !terminal {
				return errors.New("give --project, the first project's key: there is no terminal to ask on")
			}
			e.printf("Key of the first project, e.g. SHOP: ")
			line, err := lines.ReadString('\n')
			if err != nil {
				return err
			}
			project = strings.TrimSpace(line)
		}
		if err := db.CheckKey(project); err != nil {
			return err
		}
	} else if project != "" {
		return fmt.Errorf("--project is for a new database, and %s has one", s.Data)
	}
	ctx := cmd.Context()
	if ctx == nil {
		ctx = context.Background()
	}
	if err := web.CheckIssuer(ctx, s.Login.Issuer); err != nil {
		return fmt.Errorf("%s does not answer as an OpenID Connect provider: %w", s.Login.Issuer, err)
	}
	if given("client-secret-file") {
		if s.Login.ClientSecretFile, err = filepath.Abs(s.Login.ClientSecretFile); err != nil {
			return err
		}
		if _, err := os.Stat(s.Login.ClientSecretFile); err != nil {
			return err
		}
	} else if s.Login.ClientSecretFile == "" || asking {
		if !terminal {
			return errors.New("give --client-secret-file: there is no terminal to ask on")
		}
		keep := ""
		if s.Login.ClientSecretFile != "" {
			keep = " [keep]"
		}
		e.printf("Client secret (not shown)%s: ", keep)
		raw, err := term.ReadPassword(int(in.Fd()))
		e.line("")
		if err != nil {
			return err
		}
		if secret := strings.TrimSpace(string(raw)); secret != "" {
			if s.Login.ClientSecretFile, err = writeHome(secretFile, []byte(secret+"\n")); err != nil {
				return err
			}
		} else if s.Login.ClientSecretFile == "" {
			return errors.New("the provider's client secret is needed")
		}
	}
	if s.Login.Accounts == nil {
		s.Login.Accounts = []string{}
	}
	o := out{cmd.OutOrStdout()}
	if fresh {
		if err := os.MkdirAll(s.Data, 0o700); err != nil {
			return err
		}
		d, err := db.Create(s.Data)
		if err != nil {
			return err
		}
		err = d.NewProject(project)
		if closeErr := d.Close(); err == nil {
			err = closeErr
		}
		if err != nil {
			return err
		}
		o.printf("made a database in %s with the empty project %s\n", s.Data, project)
	}
	path, err := writeHomeJSON(serverFile, s)
	if err != nil {
		return err
	}
	o.printf("wrote %s\nredirect address to register with the provider: %s\n", path, s.URL+web.CallbackPath)
	if len(s.Login.Accounts) == 0 {
		o.printf("nobody may sign in yet: start the server, sign in once to see your id, then run\n  %s\n", inv("server setup --account ID"))
	}
	o.printf("start it with: %s\n", inv("server"))
	return nil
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
