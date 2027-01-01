package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"

	"github.com/hvish/taskroll"
)

func printJSON(o out, v any) error {
	enc := json.NewEncoder(o.w)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}

func fmtCmd() *cobra.Command {
	var check bool
	cmd := &cobra.Command{
		Use:   "fmt",
		Short: "Rewrite the JSONL records in canonical form",
		Long: "One record per line, keys in schema order. Run after a hand edit or a merge; with\n" +
			"--check it only reports, for CI.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			p, err := project()
			if err != nil {
				return err
			}
			bad, err := p.Format(check)
			if err != nil {
				return err
			}
			o := out{cmd.OutOrStdout()}
			if check && len(bad) > 0 {
				return fmt.Errorf("not in canonical form - run `%s`:\n    %s", inv("fmt"), strings.Join(bad, "\n    "))
			}
			for _, p := range bad {
				o.printf("formatted %s\n", p)
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&check, "check", false, "exit non-zero if a file is not canonical instead of rewriting it")
	return cmd
}

func (tr *tracker) listCmd() *cobra.Command {
	var f taskroll.Filter
	var fields, assignees []string
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List items, filtered",
		Long: "Shows open items unless --all or --status says otherwise. Filters combine with AND;\n" +
			"a repeated or comma-separated filter matches any of its values, except --label,\n" +
			"which requires every label given.",
		Example: "  TRACKER list --epic epic-3 --ready\n" +
			"  TRACKER list --label pilot --blocked --json\n" +
			"  TRACKER list --field phase=2 --size L --text import",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			x, project, err := tr.index()
			if err != nil {
				return err
			}
			if s := tr.served; s != nil && f.DependsOn != "" {
				if err := s.view.On(f.DependsOn, func(_ *taskroll.Project, id string) error { f.DependsOn = id; return nil }); err != nil {
					return err
				}
			}
			if len(fields) > 0 {
				f.Fields = map[string]string{}
				for _, kv := range fields {
					k, v, ok := strings.Cut(kv, "=")
					if !ok {
						return fmt.Errorf("--field %q is not key=value", kv)
					}
					f.Fields[k] = v
				}
			}
			if cmd.Flags().Changed("assignee") {
				if tr.served == nil {
					return taskroll.ErrNoAccounts
				}
				people, me, err := tr.served.view.People(tr.served.project)
				if err != nil {
					return err
				}
				if f.Assignees, err = x.PickAssignees(assignees, people, me); err != nil {
					return err
				}
			}
			for _, s := range f.Statuses {
				if !slices.Contains(taskroll.Statuses, s) {
					return fmt.Errorf("status %q is not one of %s", s, strings.Join(taskroll.Statuses, ", "))
				}
			}
			items := x.List(f)
			o := out{cmd.OutOrStdout()}
			if asJSON {
				rows := make([]listRow, 0, len(items))
				for _, it := range items {
					rows = append(rows, rowFor(project(it.ID), x, it))
				}
				return printJSON(o, rows)
			}
			tw := tabwriter.NewWriter(o.w, 0, 0, 2, ' ', 0)
			for _, it := range items {
				where := shortEpic(x.EpicOf(it.ID))
				if where == "" {
					where = it.Type // an entry belongs to no epic
				}
				_, _ = fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\n", it.ID, it.Status, dash(it.Size), where, clip(it.Title, 90))
			}
			_ = tw.Flush()
			o.printf("%d item(s)\n", len(items))
			return nil
		},
	}
	fl := cmd.Flags()
	fl.StringSliceVar(&f.Types, "type", nil, "task, bug, ...")
	fl.StringSliceVar(&f.Statuses, "status", nil, strings.Join(taskroll.Statuses, ", "))
	if tr.keyed() {
		fl.StringSliceVar(&f.Epics, "epic", nil, "epic id, e.g. SHOP-3")
		fl.StringSliceVar(&f.Components, "component", nil, "the part of the project a task is about, e.g. api")
	} else {
		fl.StringSliceVar(&f.Epics, "epic", nil, "epic id or its number prefix, e.g. epic-3")
	}
	tr.projectFlag(cmd, oneProjectHelp+", or "+allProjects)
	fl.StringSliceVar(&f.Labels, "label", nil, "label the item must carry, e.g. pilot")
	fl.StringSliceVar(&f.Sizes, "size", nil, "S, M or L")
	fl.StringArrayVar(&assignees, "assignee", nil, "who it is for: a name, me, or none; repeat for more; on a server")
	fl.StringArrayVar(&fields, "field", nil, "custom field match, key=value (e.g. phase=2, track=B)")
	fl.BoolVar(&f.Ready, "ready", false, "todo with every dependency done")
	fl.BoolVar(&f.Blocked, "blocked", false, "open with an unmet dependency")
	fl.StringVar(&f.DependsOn, "depends-on", "", "items that depend on this id")
	fl.StringVar(&f.Text, "text", "", "case-insensitive text in id, title, notes or description")
	fl.BoolVar(&f.All, "all", false, "include done and dropped items")
	fl.BoolVar(&asJSON, "json", false, "print JSON")
	return cmd
}

// listRow is an item plus the joins a reader of one record cannot compute.
type listRow struct {
	taskroll.Item
	Assignee   string   `json:"assignee,omitempty"`      // by the name that tells them apart
	NoAccess   bool     `json:"assignee_gone,omitempty"` // the assignee cannot use the project (any more)
	Epic       string   `json:"epic"`
	Ready      bool     `json:"ready"`
	BlockedBy  []string `json:"blocked_by,omitempty"`
	Conditions []string `json:"conditions,omitempty"`
	Dependents []string `json:"dependents,omitempty"`
	Former     []string `json:"former,omitempty"` // the ids it had in other projects
	URL        string   `json:"url,omitempty"`
}

func rowFor(p *taskroll.Project, x *taskroll.Index, it taskroll.Item) listRow {
	ids, prose := x.Blockers(it)
	r := listRow{Item: it, Assignee: it.Assignee.Label(), NoAccess: it.Assignee.Gone, Epic: x.EpicOf(it.ID), Ready: x.Ready(it), Dependents: x.Dependents(it.ID), Former: x.Former(it.ID), URL: p.URL(x, it)}
	if it.Open() {
		r.BlockedBy, r.Conditions = ids, prose
	}
	return r
}

func (tr *tracker) showCmd() *cobra.Command {
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "show <id>",
		Short: "Show one item with its dependencies and dependents",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			var r listRow
			err := tr.on(args[0], func(p *taskroll.Project, id string) error {
				x, err := p.Index()
				if err != nil {
					return err
				}
				it, ok := x.Get(id)
				if !ok {
					return &taskroll.NoItemError{ID: args[0]}
				}
				r = rowFor(p, x, it)
				return nil
			})
			if err != nil {
				return err
			}
			it := r.Item
			o := out{cmd.OutOrStdout()}
			if asJSON {
				return printJSON(o, r)
			}
			o.printf("%s  %s\n%s\n\n", it.ID, it.Title, strings.Repeat("-", min(len(it.ID)+2+len(it.Title), 100)))
			kv := func(k, v string) {
				if v != "" {
					o.printf("%-11s %s\n", k+":", v)
				}
			}
			kv("formerly", strings.Join(r.Former, ", "))
			kv("epic", r.Epic)
			kv("type", it.Type)
			kv("status", it.Status)
			kv("done", it.Done)
			if it.Assignee.Gone {
				r.Assignee += " (no access)"
			}
			kv("assignee", r.Assignee)
			kv("component", it.Component)
			kv("size", strings.TrimSpace(it.Size+it.SizeNote))
			if it.Blocker {
				kv("blocker", "yes")
			}
			kv("labels", strings.Join(it.Labels, ", "))
			for _, k := range sortedKeys(it.Fields) {
				kv(k, it.Fields[k])
			}
			kv("depends", strings.Join(it.Depends, ", "))
			kv("blocked by", strings.Join(r.BlockedBy, ", "))
			kv("conditions", strings.Join(r.Conditions, "; "))
			kv("dependents", strings.Join(r.Dependents, ", "))
			kv("closes", strings.Join(it.Closes, ", "))
			for _, n := range it.Notes {
				kv("note", n)
			}
			kv("link", r.URL)
			if text := it.Description + strings.TrimSpace(it.Intro); text != "" {
				o.printf("\n%s\n", text)
			}
			for _, c := range it.Comments {
				who := c.Author.Name
				if who == "" {
					who = "-"
				}
				when := c.Date
				if at, err := time.Parse(time.RFC3339, c.At); err == nil {
					when = at.Local().Format("2006-01-02 15:04")
				}
				o.printf("\n[%s %s]\n%s\n", when, who, c.Body)
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&asJSON, "json", false, "print JSON")
	return cmd
}

func (tr *tracker) statusCmd() *cobra.Command {
	var on string
	cmd := &cobra.Command{
		Use:   "status <id> <status>",
		Short: "Move an item through the workflow",
		Long: "Statuses: " + strings.Join(taskroll.Statuses, ", ") + ". Moving to done stamps the date\n" +
			"(--on, default today); moving out of done clears it. A dropped item keeps its\n" +
			"record, so its id stays spent, but renders no line in the epic file.",
		Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			return tr.runSetStatus(out{cmd.OutOrStdout()}, args[0], args[1], on)
		},
	}
	cmd.Flags().StringVar(&on, "on", "", "done date, YYYY-MM-DD; default today")
	return cmd
}

func (tr *tracker) doneCmd() *cobra.Command {
	var on string
	cmd := &cobra.Command{
		Use:   "done <id>",
		Short: "Mark an item done and stamp the date it shipped",
		Long:  "Shorthand for `status <id> done`. Use the PR merge date, not the date the work was written.",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return tr.runSetStatus(out{cmd.OutOrStdout()}, args[0], taskroll.StatusDone, on)
		},
	}
	cmd.Flags().StringVar(&on, "on", "", "date it shipped, YYYY-MM-DD; default today")
	return cmd
}

func (tr *tracker) runSetStatus(o out, id, status, on string) error {
	return tr.on(id, func(p *taskroll.Project, id string) error {
		if !p.Initialised() {
			return taskroll.ErrNotInitialised
		}
		it, err := p.Store(tr.actor(p.Dir)).SetStatus(id, status, on)
		if err != nil {
			return err
		}
		o.printf("%s is %s\n", it.ID, it.Status)
		regenerated(o, p)
		return nil
	})
}

func (tr *tracker) editCmd() *cobra.Command {
	var (
		epic, project, title, size             string
		component                              string
		sizeNote, description                  string
		blocker                                bool
		addLabels, rmLabels, addDeps, rmDeps   []string
		addCloses, rmCloses, addNotes, rmNotes []string
		setFields                              []string
		ff                                     fieldFlags
	)
	assignee := func() *string { return nil }
	cmd := &cobra.Command{
		Use:   "edit <id>",
		Short: "Change an item's fields",
		Long: "Only the flags given change anything. List fields take --add-X and --remove-X;\n" +
			"removing a value the item does not have is an error, so a typo is not a no-op.\n\n" +
			"--epic moves a task to another epic. It keeps its id, and a comment records the move.",
		Example: "  TRACKER edit PAY-005 --size L --add-depends API-004 --add-label pilot\n" +
			"  TRACKER edit PAY-031 --field quarter=Q3 --no-blocker\n" +
			"  TRACKER edit PAY-031 --epic epic-3-refunds",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ch := cmd.Flags().Changed
			if ch("epic") && epic == "" {
				return errors.New("--epic needs the epic to move to")
			}
			e := taskroll.Edit{
				Epic: epic, Fields: map[string]string{},
				Labels: taskroll.ListEdit{Add: addLabels, Remove: rmLabels}, Depends: taskroll.ListEdit{Add: addDeps, Remove: rmDeps},
				Closes: taskroll.ListEdit{Add: addCloses, Remove: rmCloses}, Notes: taskroll.ListEdit{Add: addNotes, Remove: rmNotes},
			}
			for _, f := range []struct {
				flag string
				from *string
				to   **string
			}{
				{"title", &title, &e.Title}, {"size", &size, &e.Size},
				{"size-note", &sizeNote, &e.SizeNote}, {"description", &description, &e.Description},
			} {
				if ch(f.flag) {
					*f.to = f.from
				}
			}
			// Elsewhere these two can be fields of the tracker's own.
			if tr.keyed() && ch("component") {
				e.Component = &component
			}
			e.Assignee = assignee()
			moves := tr.served != nil && ch("project")
			if ch("no-blocker") {
				blocker = false
			}
			if ch("blocker") || ch("no-blocker") {
				e.Blocker = &blocker
			}
			for k, v := range ff.fields {
				if ch(flagName(k)) {
					e.Fields[k] = *v
				}
			}
			for _, kv := range setFields {
				k, v, ok := strings.Cut(kv, "=")
				if !ok {
					return fmt.Errorf("--field %q is not key=value; an empty value removes the field", kv)
				}
				e.Fields[k] = v
			}
			return tr.on(args[0], func(p *taskroll.Project, id string) error {
				if !p.Initialised() {
					return taskroll.ErrNotInitialised
				}
				o := out{cmd.OutOrStdout()}
				var it taskroll.Item
				var err error
				if moves {
					it, err = tr.served.view.Move(tr.served.actor, id, project, e)
				} else {
					it, err = p.Edit(tr.actor(p.Dir), id, e)
				}
				if err != nil {
					return err
				}
				tr.noteAssignee(e.Assignee, it)
				if !strings.EqualFold(it.ID, id) {
					o.printf("%s is now %s, and is found by both\n", id, it.ID)
				} else {
					o.printf("updated %s\n", it.ID)
				}
				if it.Type == taskroll.TypeTask || it.Type == taskroll.TypeBug {
					o.printf("  %s\n", p.Markdown().RenderLine(it))
				}
				regenerated(o, p)
				return nil
			})
		},
	}
	fl := cmd.Flags()
	fl.StringVar(&epic, "epic", "", "move the task to this epic, e.g. epic-3-refunds")
	if tr.keyed() {
		fl.Lookup("epic").Usage = "move the task to this epic, e.g. SHOP-3"
		fl.StringVar(&component, "component", "", "the part of the project it is about, e.g. api; empty clears it")
	}
	if tr.served != nil {
		cmd.Long += "\n\n--project KEY with --epic moves it to an epic of another project. It gets an id there, and\n" +
			"the old one leads to it from then on."
		cmd.Example = "  TRACKER edit SHOP-5 --size L --add-depends API-4 --add-label pilot\n" +
			"  TRACKER edit SHOP-5 --epic SHOP-3 --component ''\n" +
			"  TRACKER edit SHOP-5 --project API --epic API-3"
		fl.StringVar(&project, "project", "", "move the task to this project, by its key; needs --epic")
	}
	fl.StringVar(&title, "title", "", "new title")
	fl.StringVar(&size, "size", "", "one of the tracker's sizes (S, M, L by default); empty clears it")
	fl.StringVar(&sizeNote, "size-note", "", "text after the size, e.g. ' per card'")
	fl.StringArrayVar(&setFields, "field", nil, "set a custom field, key=value; key= removes it")
	fl.BoolVar(&blocker, "blocker", false, "mark as [BLOCKER]")
	fl.Bool("no-blocker", false, "clear [BLOCKER]")
	fl.StringVar(&description, "description", "", "markdown description")
	fl.StringSliceVar(&addLabels, "add-label", nil, "")
	fl.StringSliceVar(&rmLabels, "remove-label", nil, "")
	fl.StringSliceVar(&addDeps, "add-depends", nil, "")
	fl.StringSliceVar(&rmDeps, "remove-depends", nil, "")
	fl.StringSliceVar(&addCloses, "add-closes", nil, "")
	fl.StringSliceVar(&rmCloses, "remove-closes", nil, "")
	fl.StringArrayVar(&addNotes, "add-note", nil, "a short note shown on the task line")
	fl.StringArrayVar(&rmNotes, "remove-note", nil, "")
	ff, assignee = tr.fieldFlags(cmd, tr.editSettings(), "; empty clears it", false)
	return cmd
}

func (tr *tracker) commentCmd() *cobra.Command {
	var body, author string
	cmd := &cobra.Command{
		Use:   "comment <id>",
		Short: "Add a dated comment to an item",
		Long:  "Comments live in the JSONL only; the generated epic files do not show them. Read them with show.",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return tr.on(args[0], func(p *taskroll.Project, id string) error {
				if !p.Initialised() {
					return taskroll.ErrNotInitialised
				}
				by := author
				if by == "" {
					by = tr.actor(p.Dir)
				}
				it, err := p.Store(by).Comment(id, body)
				if err != nil {
					return err
				}
				out{cmd.OutOrStdout()}.printf("%s has %d comment(s)\n", it.ID, len(it.Comments))
				return nil
			})
		},
	}
	cmd.Flags().StringVar(&body, "body", "", "the comment, markdown (required)")
	if tr.served == nil { // a server signs a comment with the token's owner
		cmd.Flags().StringVar(&author, "author", "", "who wrote it; default the tracker user (see whoami)")
	}
	_ = cmd.MarkFlagRequired("body")
	return cmd
}

func (tr *tracker) epicListCmd() *cobra.Command {
	var asJSON, all bool
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List epics with open, done, ready and blocked counts",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			x, _, err := tr.index()
			if err != nil {
				return err
			}
			var rows []taskroll.EpicSummary
			for _, e := range x.Epics() {
				if all || (e.Archived == "" && (e.Open > 0 || e.Done == 0)) {
					rows = append(rows, e)
				}
			}
			o := out{cmd.OutOrStdout()}
			if asJSON {
				return printJSON(o, rows)
			}
			tw := tabwriter.NewWriter(o.w, 0, 0, 2, ' ', 0)
			_, _ = fmt.Fprintln(tw, "EPIC\tOPEN\tREADY\tBLOCKED\tDONE\tTITLE")
			for _, e := range rows {
				_, _ = fmt.Fprintf(tw, "%s\t%d\t%d\t%d\t%d\t%s\n", e.ID, e.Open, e.Ready, e.Blocked, e.Done, clip(e.Title, 60))
			}
			return tw.Flush()
		},
	}
	cmd.Flags().BoolVar(&asJSON, "json", false, "print JSON")
	cmd.Flags().BoolVar(&all, "all", false, "include finished and archived epics")
	tr.projectFlag(cmd, oneProjectHelp+", or "+allProjects)
	return cmd
}

func sortedKeys(m map[string]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

func shortEpic(id string) string {
	if _, _, ok := taskroll.Keyed(id); ok {
		return id
	}
	if i := strings.Index(id[min(len(id), 5):], "-"); i >= 0 {
		return id[:5+i]
	}
	return id
}

func dash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

func clip(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n-1]) + "…"
}

func initCmd() *cobra.Command {
	var dir string
	var there taskroll.Config
	cmd := &cobra.Command{
		Use:   "init",
		Short: "Set up a tracker in this repository",
		Long: "Writes " + taskroll.ConfigFile + " at the current directory (run it at the repository root),\n" +
			"naming the tracker directory, and creates that directory with data/ and a README.\n" +
			"Every other command finds the tracker by walking up to the config.\n\n" +
			"With --server the tracker lives on a taskroll server and the repository holds only\n" +
			"its address and the key of its project there. When several repositories share a\n" +
			"project, --component names the part each one is, and add sets it on their tasks.",
		Example: "  TRACKER init\n  TRACKER init --dir planning/tasks\n" +
			"  TRACKER init --server https://tasks.example.com --project SHOP --component api",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			wd, err := os.Getwd()
			if err != nil {
				return err
			}
			if root, _, err := taskroll.FindConfig(wd); err == nil {
				return fmt.Errorf("already initialised: %s", filepath.Join(root, taskroll.ConfigFile))
			}
			if there != (taskroll.Config{}) {
				if there.Server == "" {
					return errors.New("--project and --component are for a tracker on a server; give its --server")
				}
				if cmd.Flags().Changed("dir") {
					return errors.New("give --dir or --server, not both: a tracker has one home")
				}
				if err := taskroll.InitServer(wd, there); err != nil {
					return err
				}
				o := out{cmd.OutOrStdout()}
				o.printf("wrote %s; the tracker is on %s\nsign in with: %s\n", taskroll.ConfigFile, there.Server, inv("login"))
				if there.Project == "" {
					o.printf("then choose its project: see %s, and add \"project\": \"KEY\" to %s\n", inv("project list"), taskroll.ConfigFile)
				}
				return nil
			}
			path, err := taskroll.Init(wd, taskroll.Config{Dir: dir})
			if err != nil {
				return err
			}
			o := out{cmd.OutOrStdout()}
			o.printf("wrote %s; tracker in %s\nyou are %q (change with: %s)\n", taskroll.ConfigFile, path, taskroll.Actor(wd), inv("config user NAME"))
			rel, err := filepath.Rel(wd, path)
			if err != nil {
				return err
			}
			// Outside a repository there is nothing to merge; init still
			// succeeds, and config merge-driver can run once there is one.
			if _, err := setUpMerge(wd, rel, ""); err != nil {
				o.printf("merge driver not set up (%v); run %s inside the repository\n", err, inv("config merge-driver"))
				return nil
			}
			o.line("records merge by id: merge drivers in .git/config, routing in .gitattributes")
			return nil
		},
	}
	cmd.Flags().StringVar(&dir, "dir", taskroll.DefaultDir, "tracker directory, relative to the repository root")
	cmd.Flags().StringVar(&there.Server, "server", "", "address of the taskroll server that holds the tracker")
	cmd.Flags().StringVar(&there.Project, "project", "", "key of the project on that server, e.g. SHOP")
	cmd.Flags().StringVar(&there.Component, "component", "", "the part of that project this repository is, e.g. api")
	return cmd
}

func (tr *tracker) whoamiCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "whoami",
		Short: "Print the name recorded as created_by, closed_by and comment author",
		Long: "Resolved from TASKROLL_USER, then git config " + taskroll.UserKey + ", then git config user.name,\n" +
			"then the login name.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			dir, err := tr.dir()
			if err != nil {
				return err
			}
			out{cmd.OutOrStdout()}.line(tr.actor(dir))
			return nil
		},
	}
}

func configCmd(tr *tracker) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "config",
		Short: "Show the tracker's settings and set up this clone",
		Args:  cobra.NoArgs,
		RunE:  groupRunE,
	}
	cmd.AddCommand(&cobra.Command{
		Use:   "user <name>",
		Short: "Set the name this clone records, in the local git config (never committed)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			dir, err := trackerDir()
			if err != nil {
				return err
			}
			if err := taskroll.SetUser(dir, strings.TrimSpace(args[0])); err != nil {
				return err
			}
			out{cmd.OutOrStdout()}.printf("you are %q\n", taskroll.Actor(dir))
			return nil
		},
	}, configMergeDriverCmd(), tr.configShowCmd())
	return cmd
}

func (tr *tracker) configShowCmd() *cobra.Command {
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "show",
		Short: "List every setting in " + taskroll.SettingsFile + ", its value, and whether it is set or the default",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			p, err := tr.project() // warns about a newer format
			if err != nil {
				return err
			}
			entries, format, err := p.SettingEntries()
			if err != nil {
				return err
			}
			o := out{cmd.OutOrStdout()}
			if asJSON {
				return printJSON(o, struct {
					Format   string                  `json:"format"`
					Settings []taskroll.SettingEntry `json:"settings"`
				}{format.String(), entries})
			}
			file := filepath.Join(p.Dir, taskroll.SettingsFile)
			if tr.served != nil {
				file = taskroll.SettingsFile // where a server keeps it is its own business
			}
			o.printf("%s, format %s\n\n", file, format)
			for _, e := range entries {
				// What a project changed is what differs from the default,
				// whether or not the file spells the default out.
				note, needs := "default", ""
				if !e.Default {
					note = "custom"
				}
				if e.Needs != nil {
					needs = fmt.Sprintf("  (setting it needs format %s: %s)", e.Needs, inv("upgrade"))
				}
				o.printf("%-18s %-7s %s%s\n", e.Key, note, e.Value, needs)
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&asJSON, "json", false, "print JSON")
	tr.projectFlag(cmd, oneProjectHelp)
	return cmd
}

func upgradeCmd() *cobra.Command {
	var to string
	var dryRun bool
	cmd := &cobra.Command{
		Use:   "upgrade",
		Short: "Move the tracker to a newer format",
		Long: "Changes the format in " + taskroll.SettingsFile + " and nothing else, so the diff is the one line\n" +
			"that decides which taskroll releases can read the tracker. Settings the new format\n" +
			"adds are listed, not written: set the ones you want by hand. A tracker without the\n" +
			"file gets one with every setting at its default.\n\n" +
			"A tracker stays with its first number: format 2, whose ids are a project's key and a\n" +
			"number, is what a server exports, and comes from importing a tracker there.\n\n" +
			"Upgrading taskroll never does this on its own. Commit the change by itself, once\n" +
			"everyone who works on the tracker runs a release that reads the new format.",
		Example: "  TRACKER upgrade --dry-run\n  TRACKER upgrade\n  TRACKER upgrade --to 1.1",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			dir, err := trackerDir()
			if err != nil {
				return err
			}
			target := taskroll.CurrentFormat
			if s, err := taskroll.LoadSettings(dir); err == nil && s.Key != "" {
				target = taskroll.KeyedFormat
			}
			if to != "" {
				if err := json.Unmarshal([]byte(strconv.Quote(to)), &target); err != nil {
					return err
				}
			}
			res, err := taskroll.UpgradeFormat(dir, target, dryRun)
			if err != nil {
				return err
			}
			o := out{cmd.OutOrStdout()}
			rel := res.Path
			if wd, err := os.Getwd(); err == nil {
				if r, err := filepath.Rel(wd, res.Path); err == nil {
					rel = r
				}
			}
			would := ""
			if dryRun {
				would = "would be "
			}
			switch {
			case res.Created:
				o.printf("%s: %swritten at format %s with every setting at its default\n", rel, would, res.To)
			case res.From == res.To:
				o.printf("%s is already format %s\n", rel, res.To)
				return nil
			default:
				o.printf("%s: %sformat %s → %s\n", rel, would, res.From, res.To)
			}
			if len(res.New) > 0 {
				o.printf("\nNew since %s, not set, so the defaults apply:\n", res.From)
				for _, n := range res.New {
					o.printf("  %-18s %s\n", n.Key, n.Help)
				}
			}
			o.printf("\n%s\n", taskroll.ReadersOf(res.To))
			if !dryRun {
				o.printf("\nCommit it on its own:\n  git commit -m \"chore: move tracker to format %s\" %s\n", res.To, rel)
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&to, "to", "", "format to move to, such as 1.1; default the newest this build writes")
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "say what would change and write nothing")
	return cmd
}

// maxWeeks is twenty years: a server must not make a table of any length
// asked for.
const maxWeeks = 1040

func (tr *tracker) velocityCmd() *cobra.Command {
	var weeks int
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "velocity",
		Short: "Items created, done and dropped per week, with size points and cycle time",
		Long: "Done counts by the ship date; points count sizes at the legend's midpoint (S 1,\n" +
			"M 2.5, L 4.5 days). Created and dropped read the audit stamps, which records\n" +
			"migrated from markdown do not carry, so weeks before 2026-09-28 undercount them.\n" +
			"Cycle time is creation to close, for done items that carry both stamps.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if weeks < 1 || weeks > maxWeeks {
				return fmt.Errorf("--weeks must be from 1 to %d", maxWeeks)
			}
			p, err := tr.project()
			if err != nil {
				return err
			}
			x, err := p.Index()
			if err != nil {
				return err
			}
			rows := taskroll.Velocity(x.Files, weeks, time.Now(), p.Settings.Points())
			cycle := taskroll.CycleTimes(x.Files)
			o := out{cmd.OutOrStdout()}
			if asJSON {
				return printJSON(o, map[string]any{"weeks": rows, "cycle_days": cycle})
			}
			tw := tabwriter.NewWriter(o.w, 0, 0, 2, ' ', tabwriter.AlignRight)
			_, _ = fmt.Fprintln(tw, "WEEK OF\tCREATED\tDONE\tPOINTS\tDROPPED\t")
			for _, w := range rows {
				_, _ = fmt.Fprintf(tw, "%s\t%d\t%d\t%.1f\t%d\t\n", w.Start, w.Created, w.Done, w.Points, w.Dropped)
			}
			_ = tw.Flush()
			if len(cycle) > 0 {
				o.printf("cycle time: median %.1f days over %d item(s)\n", cycle[len(cycle)/2], len(cycle))
			}
			return nil
		},
	}
	tr.projectFlag(cmd, oneProjectHelp)
	cmd.Flags().IntVar(&weeks, "weeks", 8, "how many weeks back, including this one")
	cmd.Flags().BoolVar(&asJSON, "json", false, "print JSON")
	return cmd
}
