package cli

import (
	"github.com/spf13/cobra"

	"github.com/hvish/taskroll"
)

func (tr *tracker) reorderCmd() *cobra.Command {
	var to taskroll.Place
	cmd := &cobra.Command{
		Use:   "reorder <id>",
		Short: "Move a task or an epic up or down in the order",
		Long: "The order is the priority: the epics from the first to the last, and in each its tasks.\n" +
			"list, list --ready, epic list and the board go by it. A task goes to another place\n" +
			"among those of its epic, an epic among those of its project; edit --epic takes a task to\n" +
			"another epic. What is new goes last.\n\n" +
			"With both --after and --before the two have to be in that order still.\n\n" +
			"In a repository this moves the task's line in the records. Epics are sorted there only\n" +
			"in a tracker of format 2, whose ids are KEY-N; else they go by their number.",
		Example: "  TRACKER reorder SHOP-12 --before SHOP-7\n  TRACKER reorder SHOP-3 --first",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return tr.on(args[0], func(p *taskroll.Project, id string) error {
				if err := p.Reorder(id, to); err != nil {
					return err
				}
				o := out{cmd.OutOrStdout()}
				o.printf("%s is %s\n", id, where(to))
				regenerated(o, p)
				return nil
			})
		},
	}
	cmd.Flags().StringVar(&to.Before, "before", "", "put it before this item")
	cmd.Flags().StringVar(&to.After, "after", "", "put it after this item")
	cmd.Flags().BoolVar(&to.First, "first", false, "put it before all the others")
	cmd.Flags().BoolVar(&to.Last, "last", false, "put it after all the others")
	return cmd
}

func where(to taskroll.Place) string {
	switch {
	case to.First:
		return "first"
	case to.Last:
		return "last"
	case to.Before != "":
		return "before " + to.Before
	}
	return "after " + to.After
}
