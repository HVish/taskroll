package cli

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"runtime/debug"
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
		Short: "Host projects for several people and machines",
		Long: "Serves projects to browsers, which sign in with an OpenID Connect provider, and to\n" +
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
	cmd.AddCommand(serverSetupCmd(), serverImportCmd(), serverExportCmd(), serverSettingsCmd())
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
	// Every project has to read, so that a damaged one is found now.
	if _, _, err := store.For("", everything).Index(""); err != nil {
		return err
	}
	secret, err := os.ReadFile(s.Login.ClientSecretFile)
	if err != nil {
		return err
	}
	cfg := hostedConfig(store, origin, mayUse(s.Login.Accounts))
	cfg.Issuer, cfg.ClientID, cfg.ClientSecret = s.Login.Issuer, s.Login.ClientID, strings.TrimSpace(string(secret))
	cfg.Accounts, cfg.State = s.Login.Accounts, filepath.Join(root, "server")
	if err := introduce(store, cfg.Accounts, cfg.State); err != nil {
		return err
	}
	srv, err := web.NewHosted(cfg)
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

// mayUse is the one rule for who may see and change a project. Every account
// that gets in may use every project, for now. One that is taken off the list
// may use none, and so is assigned no more tasks.
func mayUse(accounts []string) db.Access {
	return func(account, _ string) bool { return slices.Contains(accounts, account) }
}

// introduce tells the database who signed in before it kept that, from the log
// of changes, so that they can be assigned tasks without signing in again.
func introduce(store *db.DB, accounts []string, state string) error {
	missing, err := store.Unknown(accounts)
	if err != nil || len(missing) == 0 {
		return err
	}
	names, err := web.SignedInAs(state)
	if err != nil {
		return err
	}
	for _, account := range missing {
		if name, ok := names[account]; ok {
			if _, err := store.SignedIn(account, name); err != nil {
				return err
			}
		}
	}
	return nil
}

// everything is the rule for the server itself, which is nobody's account.
func everything(_, _ string) bool { return true }

// hostedConfig ties the board and the commands to the projects in store that
// the rule may gives each account.
func hostedConfig(store *db.DB, origin string, may db.Access) web.HostedConfig {
	board := func(account string) db.Board {
		v := store.Board(account, may)
		v.Link = func(id string) string { return web.ItemURL(origin, id) }
		return v
	}
	return web.HostedConfig{
		URL:      origin,
		Projects: func(account string) web.Projects { return board(account) },
		Run: func(account, actor string, req web.CommandRequest) (web.Ran, error) {
			return runServed(board(account).View, actor, req) // which deletes no project
		},
		SignedIn: store.SignedIn,
		Name:     store.Name,
		Check:    store.Check,
	}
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
	var data, name, mapFile string
	cmd := &cobra.Command{
		Use:   "import KEY DIR",
		Short: "Copy a tracker's files into the server's database as a project",
		Long: "Copies the tracker directory DIR (the one with taskroll.json) into a new project with\n" +
			"the key KEY, and makes the database if there is none.\n\n" +
			"On a server every id is KEY-N. A tracker that a server exported has such ids and keeps\n" +
			"them. Any other is numbered from 1: each epic followed by its tasks, then the entries,\n" +
			"then what is archived. Every mention of an old id in the records and the archive\n" +
			"follows; --map writes which became which, for everything outside the tracker that\n" +
			"mentions one.\n\n" +
			"Before the copy is kept it is read back, the old ids are put in place and the result is\n" +
			"compared with DIR, which is not changed. Its README.md is not copied.",
		Example: "  TRACKER server import SHOP docs/tasks --name 'Web shop' --map ids.tsv",
		Args:    cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			root, err := dataDir(data)
			if err != nil {
				return err
			}
			// Nothing is made for an import that cannot work.
			key := taskroll.ProjectKey(args[0])
			if err := taskroll.CheckKey(key); err != nil {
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
			// The file is written before the project is kept, so there is no
			// project whose old ids nobody can look up.
			var ready func(db.Imported) error
			if mapFile != "" {
				ready = func(res db.Imported) error { return writeMap(mapFile, res.IDs) }
			}
			// Tasks go only to accounts on the server's list, as on the board.
			s, err := readServerSettings()
			if err != nil {
				return err
			}
			res, err := d.Import(key, args[1], name, mayUse(s.Login.Accounts), ready)
			if err != nil {
				return err
			}
			o := out{cmd.OutOrStdout()}
			o.printf("imported %d item(s) as %s into %s\n", res.Items, key, filepath.Join(root, db.FileName))
			switch {
			case len(res.IDs) == 0:
				o.line("every item kept its id")
			case mapFile != "":
				o.printf("%d id(s) changed; %s has the old and the new ones\n", len(res.IDs), mapFile)
			default:
				o.printf("%d id(s) changed, the first from %s to %s\n", len(res.IDs), res.IDs[0][0], res.IDs[0][1])
			}
			for _, p := range res.People {
				if p.Known {
					o.printf("%d task(s) of %s went to the account of that name\n", p.Tasks, p.Name)
				} else {
					o.printf("%d task(s) of %s keep the name, which is not that of one account here: assign them again\n", p.Tasks, p.Name)
				}
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&name, "name", "", "what people call the project; default the name in the tracker's settings, else the key")
	cmd.Flags().StringVar(&mapFile, "map", "", "write the old and the new ids to this new file, a pair a line with a tab between")
	cmd.Flags().StringVar(&data, "data", "", "the server's data directory; default the one set up")
	return cmd
}

func writeMap(path string, ids [][2]string) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	w := bufio.NewWriter(f)
	for _, id := range ids {
		_, _ = fmt.Fprintf(w, "%s\t%s\n", id[0], id[1])
	}
	err = w.Flush()
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	return err
}

func serverExportCmd() *cobra.Command {
	var data string
	var all bool
	cmd := &cobra.Command{
		Use:   "export KEY DIR | --all DIR",
		Short: "Write a project, or all of them, as a tracker's files",
		Long: "Writes the project KEY to the new directory DIR as a repository keeps a tracker: the\n" +
			"records, the archive, the settings and the generated markdown. The server may be running.\n\n" +
			"The tracker keeps its ids and is of format 2. A repository can go on with it, and the\n" +
			"next number after the last; it can also be imported again under the same key.\n\n" +
			"--all writes every project, each to a directory of its key in DIR, as they are at one\n" +
			"moment. Take projects that share tasks this way: between two exports, a task that moves\n" +
			"would be in both or in neither.\n\n" +
			"An export is a snapshot of a project and not a backup: tokens and the log are not in it,\n" +
			"and what is archived comes back only as its line in the archive. What is in the trash is\n" +
			"left out, though its numbers stay spent. To back up, copy the data directory; see\n" +
			"TRACKER server --help.",
		Example: "  TRACKER server export SHOP docs/tasks\n  TRACKER server export --all out",
		Args: func(cmd *cobra.Command, args []string) error {
			if all {
				return cobra.ExactArgs(1)(cmd, args)
			}
			return cobra.ExactArgs(2)(cmd, args)
		},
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
			o := out{cmd.OutOrStdout()}
			if all {
				keys, err := d.ExportAll(args[0])
				if err != nil {
					return err
				}
				o.printf("exported %d project(s) to %s: %s\n", len(keys), args[0], strings.Join(keys, ", "))
				return nil
			}
			if err := d.Export(args[0], args[1]); err != nil {
				return err
			}
			o.printf("exported %s to %s\n", taskroll.ProjectKey(args[0]), args[1])
			return nil
		},
	}
	cmd.Flags().BoolVar(&all, "all", false, "write every project, each to DIR/KEY")
	cmd.Flags().StringVar(&data, "data", "", "the server's data directory; default the one set up")
	return cmd
}

func serverSettingsCmd() *cobra.Command {
	var data string
	cmd := &cobra.Command{
		Use:   "settings KEY [FILE]",
		Short: "Print a project's settings, or replace them from a file",
		Long: "Prints the settings of the project KEY as a " + taskroll.SettingsFile + ": its name, sizes, fields and\n" +
			"collections. With FILE, replaces them by what FILE holds. The server may be running, and\n" +
			"goes by the new ones from then on.\n\n" +
			"The key and the format stay. Settings that a record would no longer pass, such as a size\n" +
			"left out that a task has, are refused, and the records named: change those first.",
		Example: "  TRACKER server settings SHOP > shop.json\n  TRACKER server settings SHOP shop.json",
		Args:    cobra.RangeArgs(1, 2),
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
			o := out{cmd.OutOrStdout()}
			if len(args) == 1 {
				raw, err := d.Settings(args[0])
				if err != nil {
					return err
				}
				o.printf("%s", raw)
				return nil
			}
			raw, err := os.ReadFile(args[1])
			if err != nil {
				return err
			}
			if err := d.SetSettings(args[0], raw); err != nil {
				return err
			}
			o.printf("replaced the settings of %s\n", taskroll.ProjectKey(args[0]))
			return nil
		},
	}
	cmd.Flags().StringVar(&data, "data", "", "the server's data directory; default the one set up")
	return cmd
}

func serverSetupCmd() *cobra.Command {
	var flags serverSettings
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
			return setUpServer(cmd, s.with(flags))
		},
	}
	serverFlags(cmd, &flags)
	return cmd
}

func setUpServer(cmd *cobra.Command, s serverSettings) error {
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
		if err := d.Close(); err != nil {
			return err
		}
		o.printf("made a database in %s; create its projects on the board, or import one\n", s.Data)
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
var reads = [][]string{{"whoami"}, {"list"}, {"show"}, {"velocity"}, {"burndown"}, {"epic", "list"}, {"config", "show"}, {"project", "list"}, {"trash"}}

// projectOf is the value of a command's own --project flag. It is needed
// before the flags can be parsed, because the project's settings add some.
func projectOf(args []string) (key string, given bool) {
	for i, a := range args {
		if a == "--" {
			break
		}
		if a == "--project" && i+1 < len(args) {
			key, given = args[i+1], true
		} else if v, ok := strings.CutPrefix(a, "--project="); ok {
			key, given = v, true
		}
	}
	return key, given
}

// runServed runs one shared command inside the server, as actor, on the
// projects view gives.
func runServed(view *db.View, actor string, req web.CommandRequest) (ran web.Ran, err error) {
	args := req.Args
	// Only a command's own name may come first: the program's flags, help
	// and completion are the client's business.
	if len(args) == 0 || !isShared(args[:min(len(args), 2)]) {
		return ran, errors.New("the server does not run this command")
	}
	ran.Write = !slices.ContainsFunc(reads, func(r []string) bool {
		return len(args) >= len(r) && slices.Equal(args[:len(r)], r)
	})
	// A command that panics must not take the server's answer, or its place in
	// the log, with it. What it had begun to write is rolled back.
	defer func() {
		if r := recover(); r != nil {
			log.Printf("command %q: %v\n%s", args[0], r, debug.Stack())
			err = errors.New("the command failed on the server, which has logged why")
		}
	}()
	s := &served{view: view, actor: actor, project: taskroll.ProjectKey(req.Project), component: req.Component}
	// To edit, --project is where the task goes; to the rest, where they run.
	if key, given := projectOf(args); given && args[0] != "edit" && taskroll.ProjectKey(key) != s.project {
		s.project, s.component = taskroll.ProjectKey(key), ""
	}
	tr := &tracker{served: s}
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
	ran.Output, ran.Project, ran.Detail = buf.String(), s.touched, s.detail
	return ran, err
}
