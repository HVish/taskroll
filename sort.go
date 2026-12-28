package taskroll

import (
	"cmp"
	"errors"
	"fmt"
	"slices"

	"github.com/hvish/taskroll/internal/order"
)

// Place is where an item goes in the order: a task among those of its epic, an
// epic among those of its project. The order is the priority, highest first.
//
// It is First, Last, or beside the neighbours named by their ids, one or both.
// With both, After has to come before Before, as whoever names them saw it.
type Place struct {
	First, Last   bool
	Before, After string
}

func (to Place) check() error {
	n := 0
	for _, given := range []bool{to.First, to.Last, to.Before != "" || to.After != ""} {
		if given {
			n++
		}
	}
	if n != 1 {
		return errors.New("name the place with one of --before ID, --after ID, --first and --last")
	}
	return nil
}

// ErrSwapped refuses a place between two items that are the other way round
// by now.
var ErrSwapped = errors.New("the order has changed since you saw it; nothing was moved")

// NotBeside refuses a neighbour that is not sorted with the item.
func NotBeside(id, neighbour, epic string) error {
	if epic == "" {
		return fmt.Errorf("%s is an epic, which is sorted among the epics of its project; %s is not one of them", id, neighbour)
	}
	return fmt.Errorf("%s is sorted among the tasks of its epic %s; %s is not one of them", id, epic, neighbour)
}

// NotSorted refuses to move an item of no epic.
func NotSorted(id string) error {
	return fmt.Errorf("%s belongs to no epic; only epics, and the tasks in them, are sorted", id)
}

// Reorder puts an item in another place in the order.
//
// In a repository the tasks of an epic are in the order of their lines, so
// one line moves. Epics are files, and go by their number until they are
// sorted. From then on each says its place, which takes format 2.
func (p *Project) Reorder(id string, to Place) error {
	if err := to.check(); err != nil {
		return err
	}
	if p.Records != nil {
		return p.Records.Reorder(id, to)
	}
	if !p.Initialised() {
		return ErrNotInitialised
	}
	s := p.Store("")
	return s.mutate(func(w *Writing) ([]*File, error) {
		f, it, err := s.editable(w.Files, id)
		if err != nil {
			return nil, err
		}
		if !f.IsEpic() {
			return nil, NotSorted(it.ID)
		}
		var beside [2]*File
		var at [2]int
		for i, n := range []string{to.After, to.Before} {
			if n == "" {
				continue
			}
			g, there, err := s.editable(w.Files, n)
			if err != nil {
				return nil, err
			}
			beside[i], at[i] = g, slices.IndexFunc(g.Items, func(x Item) bool { return x.ID == there.ID })
			switch isEpic := it.Type == TypeEpic; {
			case there.ID == it.ID:
				return nil, fmt.Errorf("%s cannot go beside itself", it.ID)
			case isEpic && there.Type != TypeEpic:
				return nil, NotBeside(it.ID, there.ID, "")
			case !isEpic && (g != f || at[i] < 0):
				return nil, NotBeside(it.ID, there.ID, f.Epic.ID)
			}
		}
		if it.Type == TypeEpic {
			return p.reorderEpic(w.Files, f, to, beside)
		}
		from := slices.IndexFunc(f.Items, func(x Item) bool { return x.ID == it.ID })
		if f.Items, err = moved(f.Items, from, to, at); err != nil {
			return nil, err
		}
		return []*File{f}, nil
	})
}

func (p *Project) reorderEpic(files []*File, f *File, to Place, beside [2]*File) ([]*File, error) {
	if !p.keyed() {
		return nil, fmt.Errorf("epics cannot be sorted in a tracker of format %d, where they go by their number; it takes a server, or a tracker of format %s", FormatMajor, KeyedFormat)
	}
	var epics []*File // which SortFiles has put in order
	for _, g := range files {
		if g.IsEpic() {
			epics = append(epics, g)
		}
	}
	list, err := moved(epics, slices.Index(epics, f), to, [2]int{slices.Index(epics, beside[0]), slices.Index(epics, beside[1])})
	if err != nil {
		return nil, err
	}
	key := func(i int) string {
		if i < 0 || i == len(list) {
			return ""
		}
		return list[i].Epic.Order
	}
	if !slices.ContainsFunc(list, func(g *File) bool { return g.Epic.Order == "" }) {
		i := slices.Index(list, f)
		if k, ok := order.Between(key(i-1), key(i+1)); ok {
			f.Epic.Order = k
			return []*File{f}, nil
		}
	}
	for i, g := range list { // the first time, or there is no room left
		g.Epic.Order = order.Nth(i)
	}
	return list, nil
}

// moved is list with the one at from in another place. at are the places of
// the neighbours after and before which it goes.
func moved[T any](list []T, from int, to Place, at [2]int) ([]T, error) {
	if to.After != "" && to.Before != "" && at[0] > at[1] {
		return nil, ErrSwapped
	}
	i := len(list)
	switch {
	case to.First:
		i = 0
	case to.Before != "":
		i = at[1]
	case to.After != "":
		i = at[0] + 1
	}
	it := list[from]
	if i > from {
		i--
	}
	return slices.Insert(slices.Delete(slices.Clone(list), from, from+1), i, it), nil
}

// compareEpics is the order of epics: those that say their place, then the
// rest by number.
func compareEpics(a, b *File) int {
	if (a.Epic.Order == "") != (b.Epic.Order == "") {
		if a.Epic.Order == "" {
			return 1
		}
		return -1
	}
	return cmp.Or(cmp.Compare(a.Epic.Order, b.Epic.Order), cmp.Compare(a.Number(), b.Number()))
}
