package cli

import (
	"context"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"

	"github.com/hvish/taskroll/internal/db"
	"github.com/hvish/taskroll/internal/web"
)

// letIn says how the first user gets in.
func letIn(users []db.User) string {
	if slices.ContainsFunc(users, func(u db.User) bool { return len(u.Identities) > 0 }) {
		return "see them with " + inv("server user list") + ", then run " + inv("server user enable N")
	}
	return "start the server, sign in once to see your id, then run " + inv("server user add ID")
}

// serverUserCmd manages who gets in. It works on the database itself: whoever
// can write that is the administrator, and there is no other.
func serverUserCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "user",
		Short: "Say who may use the server, and by which logins",
		Long: "A user has a number, a name and one or more logins. A login is a provider and the id\n" +
			"(sub) it has for somebody, because a name or an e-mail address can be given to somebody\n" +
			"else; nothing is ever linked by those. Tasks, tokens and access go by the number, so all\n" +
			"of it stays when the name or the login changes.\n\n" +
			"These commands work where the server's data is, also while it runs, and count at once.",
		Example: "  TRACKER server user add 7\n" +
			"  TRACKER server user list\n" +
			"  TRACKER server user link 1 a81b-22 --issuer https://sso.example.com",
		Args: cobra.NoArgs,
	}
	var data, issuer string
	answers := func(cmd *cobra.Command, issuer string) error {
		ctx, cancel := context.WithTimeout(cmd.Context(), 10*time.Second)
		defer cancel()
		return web.CheckIssuer(ctx, issuer)
	}
	// on runs one change, prints how the user is then, and logs it.
	on := func(cmd *cobra.Command, args []string, fn func(d *db.DB, issuer string) (db.User, error)) error {
		root, err := dataDir(data)
		if err != nil {
			return err
		}
		if issuer == "" {
			s, err := readServerSettings()
			if err != nil {
				return err
			}
			issuer = s.Login.Issuer
		}
		d, err := openDB(root)
		if err != nil {
			return err
		}
		defer func() { _ = d.Close() }()
		u, err := fn(d, issuer)
		if err != nil {
			return err
		}
		out{cmd.OutOrStdout()}.printf("%s\n", describe(u))
		if cmd.Name() == "add" || cmd.Name() == "link" {
			if err := answers(cmd, issuer); err != nil {
				warn(os.Stderr, "that login works only if %s is the provider's exact address, and none answered there: %v", issuer, err)
			}
		}
		note := append([]string{"user " + cmd.Name()}, args...)
		if strings.HasPrefix(cmd.Name(), "add") || strings.HasSuffix(cmd.Name(), "link") {
			note = append(note, issuer)
		}
		return web.Note(stateDir(root), note)
	}
	number := func(arg string) (int, error) {
		n, err := strconv.Atoi(strings.TrimPrefix(arg, "#"))
		if err != nil || n < 1 {
			return 0, fmt.Errorf("%q is not the number of a user; see them with: %s", arg, inv("server user list"))
		}
		return n, nil
	}
	needIssuer := func(issuer string) error {
		if issuer == "" {
			return fmt.Errorf("give --issuer, the provider's address: none is set by %s", inv("server setup"))
		}
		return nil
	}
	login := func(issuer, subject string) (db.Identity, error) {
		if err := needIssuer(issuer); err != nil {
			return db.Identity{}, err
		}
		return db.Identity{Issuer: issuer, Subject: subject}, nil
	}

	var name string
	add := &cobra.Command{
		Use:   "add ID",
		Short: "Let a login in as a new user",
		Long: "ID is what the provider calls the account; whoever signs in and is refused is shown it.\n" +
			"Without --name, the name comes from the provider at the first sign-in. After that it is\n" +
			"the user's own to change, on the board.\n\n" +
			"For somebody who is a user already and gets another login, use link.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return on(cmd, args, func(d *db.DB, issuer string) (db.User, error) {
				i, err := login(issuer, args[0])
				if err != nil {
					return db.User{}, err
				}
				return d.AddUser(i, name)
			})
		},
	}
	add.Flags().StringVar(&name, "name", "", "what the user is called; default the name the provider has")

	list := &cobra.Command{
		Use: "list", Short: "List the users and their logins", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			root, err := dataDir(data)
			if err != nil {
				return err
			}
			d, err := openDB(root)
			if err != nil {
				return err
			}
			defer func() { _ = d.Close() }()
			users, err := d.Users()
			if err != nil {
				return err
			}
			w := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 0, 2, ' ', 0)
			o := out{w}
			o.line("USER\tNAME\tACCESS\tLOGINS")
			for _, u := range users {
				o.printf("%d\t%s\t%s\t%s\n", u.ID, u.Name, access(u), logins(u))
			}
			if err := w.Flush(); err != nil {
				return err
			}
			o = out{cmd.OutOrStdout()}
			o.printf("%d user(s)\n", len(users))
			unknown, err := d.Unknown()
			if err != nil || len(unknown) == 0 {
				return err
			}
			o.printf("\nSigned with a name that is no user's (give them to one with: %s)\n", inv("server user credit N NAME"))
			for _, s := range unknown {
				o.printf("%6d  %q\n", s.Times, s.Name)
			}
			return nil
		},
	}

	// Each of the others is about a user by number, or a login.
	about := func(use, short string, n int, fn func(d *db.DB, id int, args []string, issuer string) (db.User, error)) *cobra.Command {
		return &cobra.Command{Use: use, Short: short, Args: cobra.ExactArgs(n), RunE: func(cmd *cobra.Command, args []string) error {
			return on(cmd, args, func(d *db.DB, issuer string) (db.User, error) {
				id, err := number(args[0])
				if err != nil {
					return db.User{}, err
				}
				return fn(d, id, args[1:], issuer)
			})
		}}
	}
	credit := &cobra.Command{
		Use: "credit N NAME...", Short: "Make what is signed with a name a user's", Args: cobra.MinimumNArgs(2),
		Long: "What a user creates, closes and comments is kept by their number and shown under the name\n" +
			"they have now. What came with an import, or is from before a server kept that, has only\n" +
			"a name. This gives everything signed with it to a user, in every project and the trash.\n" +
			"It cannot be undone. The list command shows the names that are left.",
		Example: "  TRACKER server user credit 1 'robin (laptop)' operator",
		RunE: func(cmd *cobra.Command, args []string) error {
			return on(cmd, args, func(d *db.DB, _ string) (db.User, error) {
				id, err := number(args[0])
				if err != nil {
					return db.User{}, err
				}
				u, n, err := d.Credit(id, args[1:])
				if err == nil {
					out{cmd.OutOrStdout()}.printf("%d signature(s) are now theirs\n", n)
				}
				return u, err
			})
		},
	}
	unlink := &cobra.Command{
		Use: "unlink ID", Short: "End a login", Args: cobra.ExactArgs(1),
		Long: "The login lets nobody in any more, and its sessions end. The user keeps the others, and\nthe access tokens: to stop somebody altogether, use disable.",
		RunE: func(cmd *cobra.Command, args []string) error {
			return on(cmd, args, func(d *db.DB, issuer string) (db.User, error) {
				i, err := login(issuer, args[0])
				if err != nil {
					return db.User{}, err
				}
				return d.Unlink(i)
			})
		},
	}
	adopt := &cobra.Command{
		Use: "adopt", Short: "Say which provider the logins of an earlier release are of", Args: cobra.NoArgs,
		Long: "An earlier release kept what the provider called somebody, and not which provider that\n" +
			"was. Name the one the server had then, with --issuer, before the server starts again:\n" +
			"under another, the same id can be somebody else. The provider has to answer at exactly\n" +
			"that address. Access tokens go to the same users; one that is nobody's is dropped, and\n" +
			"the file as it was stays as tokens.json.old. The server must not be running.",
		RunE: func(cmd *cobra.Command, _ []string) error {
			if !cmd.Flags().Changed("issuer") {
				return fmt.Errorf("give --issuer, the address of the provider the server had")
			}
			if err := answers(cmd, issuer); err != nil {
				return err
			}
			root, err := dataDir(data)
			if err != nil {
				return err
			}
			d, err := openDB(root)
			if err != nil {
				return err
			}
			defer func() { _ = d.Close() }()
			n, dropped, err := web.Adopt(stateDir(root), issuer, d)
			if err != nil {
				return err
			}
			o := out{cmd.OutOrStdout()}
			o.printf("%d login(s) are of %s\n", n, issuer)
			if len(dropped) > 0 {
				o.printf("dropped %d access token(s) of nobody here: %s\n", len(dropped), strings.Join(dropped, ", "))
			}
			return web.Note(stateDir(root), []string{"user adopt", issuer, fmt.Sprintf("logins=%d dropped=%d", n, len(dropped))})
		},
	}
	cmd.AddCommand(add, adopt, list, credit, unlink,
		about("link N ID", "Let a user in by another login too", 2, func(d *db.DB, id int, args []string, issuer string) (db.User, error) {
			i, err := login(issuer, args[0])
			if err != nil {
				return db.User{}, err
			}
			return d.Link(id, i)
		}),
		about("rename N NAME", "Change what a user is called", 2, func(d *db.DB, id int, args []string, _ string) (db.User, error) {
			return d.Rename(id, args[0])
		}),
		about("disable N", "Stop a user, and end their sessions and tokens for good", 1, func(d *db.DB, id int, _ []string, _ string) (db.User, error) {
			return d.SetActive(id, false)
		}),
		about("enable N", "Let a user in again", 1, func(d *db.DB, id int, _ []string, _ string) (db.User, error) {
			return d.SetActive(id, true)
		}))
	cmd.PersistentFlags().StringVar(&data, "data", "", "the server's data directory; default the one set up")
	cmd.PersistentFlags().StringVar(&issuer, "issuer", "", "the provider a login is of; default the one set up")
	return cmd
}

func access(u db.User) string {
	if u.Active {
		return "yes"
	}
	return "no"
}

func logins(u db.User) string {
	var all []string
	for _, i := range u.Identities {
		from := i.Issuer
		if from == "" {
			from = "a provider not named yet"
		}
		all = append(all, i.Subject+" at "+from)
	}
	if len(all) == 0 {
		return "none"
	}
	return strings.Join(all, ", ")
}

func describe(u db.User) string {
	return fmt.Sprintf("user %d, %s: access %s, logins: %s", u.ID, u.Name, access(u), logins(u))
}
