package cli

import (
	"errors"
	"fmt"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"github.com/hvish/taskroll"
	"github.com/hvish/taskroll/internal/db"
	"github.com/hvish/taskroll/internal/web"
)

// served is a server's side of one request.
type served struct {
	view  *db.View // what the token's owner may see and change
	actor string   // who that is
	// project and component are the ones the command is for: the flag's, else
	// what the repository names. project is a key as it is stored.
	project, component string
	touched            string   // the key of the project it was about, for the log
	detail             []string // what else the log says
}

// allProjects is what --project takes for every project at once, in any case.
const allProjects = "all"

var errNoProject = fmt.Errorf("this repository names no project on the server: add \"project\": \"KEY\" to %s, or give --project KEY", taskroll.ConfigFile)

func (s *served) open() (*taskroll.Project, error) {
	if s.project == "" {
		return nil, fmt.Errorf("%w (see them with: %s)", errNoProject, inv("project list"))
	}
	p, err := s.view.Project(s.project)
	if err != nil {
		return nil, err
	}
	s.touched = p.Settings.Key
	return p, nil
}

// on runs fn on the tracker that holds an item, with the id the item has
// now. On a server that is whichever project it is in.
func (tr *tracker) on(id string, fn func(p *taskroll.Project, id string) error) error {
	if s := tr.served; s != nil {
		return s.view.On(id, func(p *taskroll.Project, id string) error {
			s.touched = p.Settings.Key
			return fn(p, id)
		})
	}
	p, err := tr.project()
	if err != nil {
		return err
	}
	return fn(p, id)
}

// index reads the tracker, or every project when that is asked for.
func (tr *tracker) index() (*taskroll.Index, func(id string) *taskroll.Project, error) {
	if s := tr.served; s != nil && s.project == taskroll.AllProjects {
		x, in, err := s.view.Index("")
		return x, func(id string) *taskroll.Project {
			for _, p := range in {
				if p.Settings.Key == taskroll.Prefix(id) {
					return p
				}
			}
			return nil // no item is from a project that is not here
		}, err
	}
	p, err := tr.project()
	if err != nil {
		return nil, nil, err
	}
	x, err := p.Index()
	return x, func(string) *taskroll.Project { return p }, err
}

// keyed reports whether ids are made of a project's key: on a server, or in
// a repository that has what a server exported.
func (tr *tracker) keyed() bool { return tr.served != nil || tr.settings().Key != "" }

// projectFlag lets a command on a server choose the project for one run. The
// flag is read before the command is built, because the project's settings
// decide its other flags; here it is only declared.
func (tr *tracker) projectFlag(cmd *cobra.Command, help string) {
	if tr.served != nil {
		cmd.Flags().String("project", tr.served.project, help)
	}
}

const oneProjectHelp = "the project to use, by its key; default the repository's"

// errDeleteOnBoard is the answer to a command that would delete a project. It
// takes a person, signed in and typing the key: agents run commands with a
// person's token.
var errDeleteOnBoard = errors.New("a project is deleted on the board, from the menu beside its name; no command does it")

func (tr *tracker) projectCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "project",
		Short: "List, create and rename the projects on a server",
		Long: "A server holds many projects. Each has a key, which every id in it starts with and\n" +
			"which never changes, and a name, which can. One is deleted on the board only. A\n" +
			"repository names the one it adds to in " + taskroll.ConfigFile + "; a tracker kept in a\n" +
			"repository's files is one project by itself.",
		Args: cobra.NoArgs,
		RunE: groupRunE,
	}
	view := func() (*db.View, error) {
		if tr.served == nil {
			return nil, fmt.Errorf("projects are on a server, and this repository names none: see %s", inv("init --help"))
		}
		return tr.served.view, nil
	}
	var asJSON bool
	list := &cobra.Command{
		Use:   "list",
		Short: "List the projects",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			v, err := view()
			if err != nil {
				return err
			}
			all, err := v.Projects()
			if err != nil {
				return err
			}
			o, infos := out{cmd.OutOrStdout()}, web.ProjectInfos(all)
			if asJSON {
				return printJSON(o, infos)
			}
			tw := tabwriter.NewWriter(o.w, 0, 0, 2, ' ', 0)
			for _, p := range infos {
				_, _ = fmt.Fprintf(tw, "%s\t%s\n", p.Key, p.Name)
			}
			_ = tw.Flush()
			o.printf("%d project(s)\n", len(infos))
			return nil
		},
	}
	list.Flags().BoolVar(&asJSON, "json", false, "print JSON")

	// The two that write differ in one call and one word.
	write := func(use, short, long, example, done string, do func(v *db.View, key, name string) error) *cobra.Command {
		var name string
		c := &cobra.Command{
			Use: use, Short: short, Long: long, Example: example, Args: cobra.ExactArgs(1),
			RunE: func(cmd *cobra.Command, args []string) error {
				v, err := view()
				if err != nil {
					return err
				}
				if name == "" {
					return errors.New("give the project a --name")
				}
				key := taskroll.ProjectKey(args[0])
				tr.served.touched = key
				if err := do(v, key, name); err != nil {
					return err
				}
				out{cmd.OutOrStdout()}.printf(done, key, name)
				return nil
			},
		}
		c.Flags().StringVar(&name, "name", "", "what people call it (required)")
		return c
	}
	// There is no such command. It is here to say so, whatever its flags.
	del := &cobra.Command{
		Use: "delete KEY", Aliases: []string{"remove", "rm"}, Hidden: true, DisableFlagParsing: true,
		RunE: func(*cobra.Command, []string) error { return errDeleteOnBoard },
	}
	cmd.AddCommand(list, del,
		write("new KEY", "Create a project",
			"KEY is 2 to 10 letters and digits, starting with a letter; its case does not matter. A\n"+
				"whole word is fine, such as PAYMENTS. It starts every id in\n"+
				"the project, as in SHOP-12, and does not change afterwards.",
			"  TRACKER project new SHOP --name 'Web shop'",
			"created %s, %s\nto use it in a repository: "+inv("init --server URL --project KEY")+"\n", (*db.View).NewProject),
		write("rename KEY", "Give a project another name",
			"The key, and with it every id, stays.",
			"  TRACKER project rename SHOP --name 'Shop and checkout'",
			"%s is now called %s\n", (*db.View).Rename))
	return cmd
}
