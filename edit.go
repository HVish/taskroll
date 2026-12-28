package taskroll

import (
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
)

// Edit is a change to one item. What is nil or empty stays as it is.
type Edit struct {
	Epic        string // move the task to this epic, with or without the .md suffix
	Title       *string
	Size        *string // empty clears it
	SizeNote    *string
	Description *string
	Intro       *string // an epic's text, its legend included
	Blocker     *bool
	Component   *string           // empty clears it; format 2
	Assignee    *string           // as PickPerson takes it; on a server
	Fields      map[string]string // an empty value removes the field
	Labels      ListEdit
	Depends     ListEdit
	Closes      ListEdit
	Notes       ListEdit
	// If is Store.If: it can refuse the edit once the lock is held.
	If func(it Item, epic string) error
}

// ListEdit adds to and removes from a list. Removing a value that is not
// there, or adding one that is, is an error, so a typo is not a no-op.
type ListEdit struct{ Add, Remove []string }

func (e ListEdit) apply(name string, list []string) ([]string, error) {
	for _, d := range e.Remove {
		i := slices.Index(list, d)
		if i < 0 {
			return nil, fmt.Errorf("cannot remove %s %q: the item has no such value (has: %s)", name, d, strings.Join(list, ", "))
		}
		list = slices.Delete(slices.Clone(list), i, i+1)
	}
	for _, a := range e.Add {
		if slices.Contains(list, a) {
			return nil, fmt.Errorf("cannot add %s %q: already there", name, a)
		}
		list = append(list, a)
	}
	return list, nil
}

var idFirst = regexp.MustCompile(`^[A-Za-z]+-[0-9]{3}(?:\.[0-9]+)?\b`)

// refs spells the id a reference starts with in upper case, as ids are
// everywhere else. A condition in words stays as written.
func (e ListEdit) refs() ListEdit {
	norm := func(list []string) []string {
		out := make([]string, len(list))
		for i, s := range list {
			out[i] = idFirst.ReplaceAllStringFunc(strings.TrimSpace(s), strings.ToUpper)
		}
		return out
	}
	return ListEdit{Add: norm(e.Add), Remove: norm(e.Remove)}
}

// Edit changes one item, and moves it when Epic is set, as one write.
func (p *Project) Edit(actor, id string, e Edit) (Item, error) {
	var out Item
	s := p.Store(actor)
	s.If = e.If
	err := s.mutate(func(w *Writing) ([]*File, error) {
		files := w.Files
		f, it, err := s.editable(files, id)
		if err != nil {
			return nil, err
		}
		if err := p.apply(w, e, it); err != nil {
			return nil, err
		}
		if err := it.Validate(); err != nil {
			return nil, err
		}
		if err := p.CheckItem(*it); err != nil {
			return nil, err
		}
		if p.keyed() && (e.Epic != "" || len(e.Depends.Add) > 0) {
			epic := f.Epic.ID
			if e.Epic != "" {
				epic = strings.ToUpper(strings.TrimSuffix(e.Epic, ".md"))
			}
			if err := checkWaits(*it, epic); err != nil {
				return nil, err
			}
		}
		out = *it
		if e.Epic == "" {
			return []*File{f}, nil
		}
		to, err := s.move(files, f, &out, e.Epic)
		if err != nil {
			return nil, err
		}
		// The epic that gains the task is saved first: a crash between the two
		// leaves it in both files, which every command reports, not in neither.
		return []*File{to, f}, nil
	})
	return out, err
}

// taskOnly names the first thing the edit changes that an epic does not have.
func (e Edit) taskOnly() string {
	list := func(l ListEdit) bool { return len(l.Add)+len(l.Remove) > 0 }
	for _, f := range []struct {
		name  string
		given bool
	}{
		{"size", e.Size != nil}, {"size note", e.SizeNote != nil}, {"description", e.Description != nil}, {"blocker mark", e.Blocker != nil},
		{"component", e.Component != nil}, {"assignee", e.Assignee != nil}, {"fields", len(e.Fields) > 0}, {"labels", list(e.Labels)}, {"dependencies", list(e.Depends)},
		{"closes list", list(e.Closes)}, {"notes", list(e.Notes)},
	} {
		if f.given {
			return f.name
		}
	}
	return ""
}

func (p *Project) apply(w *Writing, e Edit, it *Item) error {
	if it.Type == TypeEpic && p.keyed() && e.Intro == nil {
		e.Intro, e.Description = e.Description, nil // what people call an epic's text
	}
	if name := e.taskOnly(); name != "" && it.Type == TypeEpic {
		return fmt.Errorf("%s is an epic, which has no %s; that is for its tasks", it.ID, name)
	}
	depends, closes := e.Depends.refs(), e.Closes.refs()
	if p.keyed() {
		for _, l := range []struct {
			to      *ListEdit
			from    ListEdit
			current []string
		}{{&depends, e.Depends, it.Depends}, {&closes, e.Closes, it.Closes}} {
			var err error
			if l.to.Add, err = w.refs(l.from.Add, false); err != nil {
				return err
			}
			if l.to.Remove, err = w.refs(l.from.Remove, true); err != nil {
				return err
			}
			// What is there is removed as it is written.
			for i, r := range l.from.Remove {
				if slices.Contains(l.current, r) {
					l.to.Remove[i] = r
				}
			}
		}
	} else if e.Component != nil {
		return errNoComponents
	}
	if e.Component != nil {
		it.Component = *e.Component
	}
	if e.Assignee != nil {
		var err error
		if it.Assignee, err = w.assignee(*e.Assignee); err != nil {
			return err
		}
	}
	if err := p.checkTyped(e.typed()...); err != nil {
		return err
	}
	if e.Title != nil {
		if err := p.CheckLineText("title", *e.Title); err != nil {
			return err
		}
		it.Title = strings.TrimSpace(*e.Title)
		if it.Title != "" && (it.Type == TypeTask || it.Type == TypeBug) {
			it.Title = p.TaskTitle(it.Title)
		}
	}
	if e.Intro != nil {
		if it.Type != TypeEpic {
			return fmt.Errorf("%s is no epic; it has a description", it.ID)
		}
		text, err := epicText(*e.Intro)
		if err != nil {
			return err
		}
		it.Intro = "\n"
		if text != "" {
			it.Intro = "\n" + text + "\n\n"
		}
	}
	texts := slices.Concat(e.Depends.Add, e.Closes.Add, e.Notes.Add)
	if e.SizeNote != nil {
		texts = append(texts, *e.SizeNote)
	}
	for _, v := range texts {
		if err := p.CheckLineText("value", v); err != nil {
			return err
		}
	}
	if e.Size != nil {
		it.Size = strings.ToUpper(*e.Size)
	}
	if e.SizeNote != nil {
		it.SizeNote = *e.SizeNote
	}
	if e.Blocker != nil {
		it.Blocker = *e.Blocker
	}
	if e.Description != nil {
		it.Description = *e.Description
	}
	for k, v := range e.Fields {
		if v == "" {
			delete(it.Fields, k)
			continue
		}
		if it.Fields == nil {
			it.Fields = map[string]string{}
		}
		it.Fields[k] = v
	}
	var err error
	for _, l := range []struct {
		name string
		list *[]string
		edit ListEdit
	}{
		{"label", &it.Labels, e.Labels},
		{"depends", &it.Depends, depends},
		{"closes", &it.Closes, closes},
		{"note", &it.Notes, e.Notes},
	} {
		if *l.list, err = l.edit.apply(l.name, *l.list); err != nil {
			return err
		}
	}
	return nil
}

// A move leaves a comment on the task and one on the epic it left. People
// read them as history; the record merge reads them too, because each
// epic's file is merged on its own and a task missing from one says nothing
// about where it went.
//
// A move to another project, which only a server makes, reads differently:
// for a merge the task is gone, and for allocation its id stays spent.
var (
	movedOutNote  = regexp.MustCompile(`^Moved ([A-Za-z]+-[0-9.]+) to (epic-[a-z0-9-]+)\.$`)
	movedInNote   = regexp.MustCompile(`^Moved from epic-[a-z0-9-]+ to (epic-[a-z0-9-]+)\.$`)
	keyedOutNote  = regexp.MustCompile(`^Moved (` + keyedPattern + `) to (` + keyedPattern + `)\.$`)
	keyedInNote   = regexp.MustCompile(`^Moved from ` + keyedPattern + ` to (` + keyedPattern + `)\.$`)
	movedAwayNote = regexp.MustCompile(`^Moved (` + keyedPattern + `) to (` + keyedPattern + `) as (` + keyedPattern + `)\.$`)
	arrivedNote   = regexp.MustCompile(`^Moved from (` + keyedPattern + `) to (` + keyedPattern + `); it was (` + keyedPattern + `)\.$`)
)

// FormerID is the id the task a comment is on had in another project, when
// the comment is the note of its move from there. In one a move wrote, the id
// is of the project it names.
func FormerID(c Comment) (string, bool) {
	if m := arrivedNote.FindStringSubmatch(c.Body); m != nil && Prefix(m[1]) == Prefix(m[3]) && Prefix(m[1]) != Prefix(m[2]) {
		return m[3], true
	}
	return "", false
}

// checkTyped refuses words that read as the note of a move, which only a move
// writes: a merge, an import and the count of what was given out go by them.
func (p *Project) checkTyped(texts ...string) error {
	if !p.keyed() {
		return nil
	}
	return checkTyped(texts...)
}

func checkTyped(texts ...string) error {
	for _, s := range texts {
		for _, re := range []*regexp.Regexp{keyedOutNote, keyedInNote, movedAwayNote, arrivedNote} {
			if s = strings.TrimSpace(s); re.MatchString(s) {
				return fmt.Errorf("%q reads as the note taskroll itself writes for a move; put it in other words", s)
			}
		}
	}
	return nil
}

// typed is everything in the edit that somebody wrote in words.
func (e Edit) typed() []string {
	out := slices.Concat(e.Depends.Add, e.Closes.Add, e.Notes.Add, slices.Collect(maps.Values(e.Fields)))
	for _, s := range []*string{e.Title, e.SizeNote, e.Description, e.Intro} {
		if s != nil {
			out = append(out, *s)
		}
	}
	return out
}

// WithoutProject returns a comment as somebody reads it who may not see
// every project: the note of a move that names one of those does not say
// which it was.
func WithoutProject(c Comment, seen func(key string) bool) Comment {
	for _, n := range []struct {
		re   *regexp.Regexp
		says string
	}{
		{keyedOutNote, "Moved a task to another epic."}, {keyedInNote, "Moved from another epic."},
		{movedAwayNote, "Moved a task to another project."}, {arrivedNote, "Moved from another project."},
	} {
		if !n.re.MatchString(c.Body) {
			continue
		}
		for _, id := range anyKeyedID.FindAllString(c.Body, -1) {
			if !seen(Prefix(id)) {
				c.Body = n.says
				return c
			}
		}
	}
	return c
}

var anyKeyedID = regexp.MustCompile(`\b` + keyedPattern + `\b`)

// Transfer moves a task from p into an epic of another project of the same
// server, to, and changes it on the way as e says, by the rules of to. It
// gets an id there. from and dest are what a write to each has to work with;
// whoever calls saves both, and keeps the old id leading to the task.
func (p *Project) Transfer(actor string, from *Writing, to *Project, dest *Writing, id string, e Edit) (it Item, left, joined *File, err error) {
	fail := func(err error) (Item, *File, *File, error) { return Item{}, nil, nil, err }
	s := p.Store(actor)
	s.If = e.If
	left, here, err := s.editable(from.Files, id)
	if err != nil {
		return fail(err)
	}
	if here.Type != TypeTask && here.Type != TypeBug {
		return fail(fmt.Errorf("%s is not a task; only a task moves to another project", here.ID))
	}
	if joined, err = findEpic(dest.Files, e.Epic); err != nil {
		return fail(err)
	}
	it = *here
	it.Fields = maps.Clone(here.Fields)
	if err := to.apply(dest, e, &it); err != nil {
		return fail(err)
	}
	// What the other project does not allow has to be changed with the move.
	if err := to.CheckItem(it); err != nil {
		return fail(err)
	}
	if it.ID, err = dest.Next(); err != nil {
		return fail(err)
	}
	if err := checkWaits(it, joined.Epic.ID); err != nil {
		return fail(err)
	}
	was := here.ID
	note := func(body string) Comment { return Comment{Date: s.Today(), Author: s.Actor, Body: body} }
	it.Comments = append(slices.Clone(it.Comments), note(fmt.Sprintf("Moved from %s to %s; it was %s.", left.Epic.ID, joined.Epic.ID, was)))
	if err := it.Validate(); err != nil {
		return fail(err)
	}
	left.Epic.Comments = append(left.Epic.Comments, note(fmt.Sprintf("Moved %s to %s as %s.", was, joined.Epic.ID, it.ID)))
	left.Items = slices.DeleteFunc(left.Items, func(x Item) bool { return x.ID == was })
	joined.Items = append(joined.Items, it)
	return it, left, joined, nil
}

// move takes it out of from and appends it to another epic. The task keeps
// its id: ids are allocated past every record in every file, so where a task
// lives does not matter to the next one.
func (s *Store) move(files []*File, from *File, it *Item, epic string) (*File, error) {
	if it.Type != TypeTask && it.Type != TypeBug {
		return nil, fmt.Errorf("%s is not a task; only a task moves to another epic", it.ID)
	}
	to, err := findEpic(files, epic)
	if err != nil {
		return nil, err
	}
	if to == from {
		return nil, fmt.Errorf("%s is already in %s", it.ID, to.Epic.ID)
	}
	note := func(body string) Comment { return Comment{Date: s.Today(), Author: s.Actor, Body: body} }
	it.Comments = append(it.Comments, note(fmt.Sprintf("Moved from %s to %s.", from.Epic.ID, to.Epic.ID)))
	from.Epic.Comments = append(from.Epic.Comments, note(fmt.Sprintf("Moved %s to %s.", it.ID, to.Epic.ID)))
	from.Items = slices.DeleteFunc(from.Items, func(x Item) bool { return x.ID == it.ID })
	to.Items = append(to.Items, *it)
	return to, nil
}
