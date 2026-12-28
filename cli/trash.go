package cli

import (
	"errors"
	"fmt"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"

	"github.com/hvish/taskroll"
	"github.com/hvish/taskroll/internal/db"
	"github.com/hvish/taskroll/internal/web"
)

func (tr *tracker) deleteCmd() *cobra.Command {
	var withTasks bool
	cmd := &cobra.Command{
		Use:   "delete <id>",
		Short: "Put an item in its project's trash",
		Long: "The item leaves every list, count and dependency, and restore brings it back as it was.\n" +
			"Its id is not given out again. Work that depended on it no longer waits for it.\n\n" +
			"An epic goes with the tasks it has, which takes --with-tasks. This is for a tracker on a\n" +
			"server. In a repository Git keeps what was there; set the status dropped to give an item\n" +
			"up. A whole project is deleted on the server's board.",
		Example: "  TRACKER delete SHOP-12\n  TRACKER delete SHOP-3 --with-tasks",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			s := tr.served
			if s == nil {
				return web.ErrNoTrash
			}
			// Finds the project for the log, also of a change that is refused.
			err := tr.on(args[0], func(_ *taskroll.Project, id string) error {
				gone, err := s.view.Delete(s.actor, id, func(it taskroll.Item, tasks int) error {
					if tasks > 0 && !withTasks {
						return fmt.Errorf("%s has %d task(s), which would go to the trash with it; to delete them all, add --with-tasks", it.ID, tasks)
					}
					return nil
				})
				if err != nil {
					return err
				}
				s.detail = []string{fmt.Sprintf("tasks=%d", gone.Tasks)}
				o := out{cmd.OutOrStdout()}
				o.printf("deleted %s%s\nbring it back with: %s\n", gone.ID, andTasks(gone), inv("restore "+gone.ID))
				return nil
			})
			if none := (*taskroll.NoItemError)(nil); errors.As(err, &none) {
				if _, isProject := s.view.Project(args[0]); isProject == nil {
					return errDeleteOnBoard
				}
			}
			return err
		},
	}
	cmd.Flags().BoolVar(&withTasks, "with-tasks", false, "delete an epic together with its tasks")
	return cmd
}

func andTasks(d db.Deleted) string {
	if d.Tasks == 0 {
		return ""
	}
	return fmt.Sprintf(" and its %d task(s)", d.Tasks)
}

func (tr *tracker) restoreCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "restore <id>",
		Short: "Take an item out of the trash",
		Long: "It is back in its place with all it had, and what depended on it waits for it again. An\n" +
			"epic brings back the tasks that were deleted with it, and not those deleted before.",
		Example: "  TRACKER restore SHOP-12",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			s := tr.served
			if s == nil {
				return web.ErrNoTrash
			}
			back, err := s.view.Restore(args[0])
			if s.touched = back.Project; err != nil {
				return err
			}
			s.detail = []string{fmt.Sprintf("tasks=%d", back.Tasks)}
			out{cmd.OutOrStdout()}.printf("restored %s%s\n", back.ID, andTasks(back))
			return nil
		},
	}
}

func (tr *tracker) trashCmd() *cobra.Command {
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "trash",
		Short: "List what is in the project's trash",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			s := tr.served
			if s == nil {
				return web.ErrNoTrash
			}
			if s.project == "" {
				return errNoProject
			}
			all, err := s.view.Trash(s.project)
			if err != nil {
				return err
			}
			o := out{cmd.OutOrStdout()}
			if asJSON {
				return printJSON(o, all)
			}
			tw := tabwriter.NewWriter(o.w, 0, 0, 2, ' ', 0)
			for _, d := range all {
				_, _ = fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s%s\n", d.ID, d.Type, d.At[:len(time.DateOnly)], d.By, clip(d.Title, 60), andTasks(d))
			}
			_ = tw.Flush()
			o.printf("%d in the trash; bring one back with: %s\n", len(all), inv("restore ID"))
			return nil
		},
	}
	cmd.Flags().BoolVar(&asJSON, "json", false, "print JSON")
	tr.projectFlag(cmd, oneProjectHelp+", or "+allProjects)
	return cmd
}
