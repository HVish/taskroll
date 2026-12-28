package taskroll

import (
	"fmt"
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
	Blocker     *bool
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
	err := s.Mutate(func(files []*File) ([]*File, error) {
		f, it, err := s.editable(files, id)
		if err != nil {
			return nil, err
		}
		if err := p.apply(e, it); err != nil {
			return nil, err
		}
		if err := it.Validate(); err != nil {
			return nil, err
		}
		if err := p.CheckItem(*it); err != nil {
			return nil, err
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

func (p *Project) apply(e Edit, it *Item) error {
	if e.Title != nil {
		if err := p.CheckLineText("title", *e.Title); err != nil {
			return err
		}
		it.Title = strings.TrimSpace(*e.Title)
		if it.Title != "" && (it.Type == TypeTask || it.Type == TypeBug) {
			it.Title = p.TaskTitle(it.Title)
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
		{"depends", &it.Depends, e.Depends.refs()},
		{"closes", &it.Closes, e.Closes.refs()},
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
var (
	movedOutNote = regexp.MustCompile(`^Moved ([A-Za-z]+-[0-9.]+) to (epic-[a-z0-9-]+)\.$`)
	movedInNote  = regexp.MustCompile(`^Moved from epic-[a-z0-9-]+ to (epic-[a-z0-9-]+)\.$`)
)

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
