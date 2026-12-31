package taskroll

import (
	"fmt"
	"slices"
	"strings"
	"time"
)

// Store writes a tracker directory. Every change runs the same way, under
// the directory's lock: load every file, apply the change, check the rules
// that span files, save what changed, then Render. Nothing reads a record
// outside the lock and writes it back inside, which is how two processes
// used to lose one another's writes.
type Store struct {
	Dir   string
	Actor string // who is acting; stamped as created_by, closed_by, comment author
	User  int    // their number on a server, 0 in a repository
	// Now is the clock every stamp reads; nil means time.Now.
	Now func() time.Time
	// If, when set, sees the item an update is about to change, and its epic,
	// once the lock is held; an error from it refuses the change. A caller
	// that showed somebody the item first uses it to notice it has changed.
	If func(it Item, epic string) error
	// Render regenerates whatever the project derives from the records. It
	// runs inside the lock, so a view never reflects half a change.
	Render func() error
	// Records, when set, holds the records instead of files in Dir.
	Records Records

	// next gives out the next id in a tracker of format 2 in Dir.
	next  func(files []*File) (string, error)
	keyed bool // the ids are a project's key and a number
}

func (s *Store) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

// by is the acting user, as a record is signed.
func (s *Store) by() Person { return Person{Name: s.Actor, ID: s.User} }

// Stamp is the current time as the audit fields store it.
func (s *Store) Stamp() string { return s.now().UTC().Format(time.RFC3339) }

// Today is the local calendar date, as done dates and comments store it.
func (s *Store) Today() string { return s.now().Format("2006-01-02") }

// Mutate runs fn over every file under the lock. fn returns the files it
// changed or created; they are checked together with the rest and saved.
func (s *Store) Mutate(fn func(files []*File) ([]*File, error)) error {
	return s.mutate(func(w *Writing) ([]*File, error) { return fn(w.Files) })
}

// mutate is Mutate for a change that needs an id, or names another item.
func (s *Store) mutate(fn func(w *Writing) ([]*File, error)) error {
	if s.Records != nil {
		return s.Records.Write(func(w *Writing) (Change, error) {
			changed, err := fn(w)
			if err != nil {
				return Change{}, err
			}
			return Change{Files: changed}, withChanged(w.Files, changed)
		})
	}
	unlock, err := Lock(s.Dir)
	if err != nil {
		return err
	}
	defer unlock()
	files, err := Load(s.Dir)
	if err != nil {
		return err
	}
	changed, err := fn(&Writing{Files: files, Next: func() (string, error) { return s.next(files) }})
	if err != nil {
		return err
	}
	if err := withChanged(files, changed); err != nil {
		return err
	}
	for _, f := range changed {
		if err := f.Save(); err != nil {
			return err
		}
	}
	if s.Render != nil {
		return s.Render()
	}
	return nil
}

// Update applies change to the record with the given id. change returns an
// error to abort without writing. An archived epic's records do not change.
func (s *Store) Update(id string, change func(it *Item) error) (Item, error) {
	var out Item
	err := s.Mutate(func(files []*File) ([]*File, error) {
		f, it, err := s.editable(files, id)
		if err != nil {
			return nil, err
		}
		if err := change(it); err != nil {
			return nil, err
		}
		if err := it.Validate(); err != nil {
			return nil, err
		}
		out = *it
		return []*File{f}, nil
	})
	return out, err
}

// editable finds the record an update is about to change.
func (s *Store) editable(files []*File, id string) (*File, *Item, error) {
	f, i, ok := Find(files, id)
	if !ok {
		return nil, nil, &NoItemError{id}
	}
	if f.Epic.Archived != "" {
		return nil, nil, fmt.Errorf("%s is archived at %s and no longer changes", f.Epic.ID, f.Epic.Archived)
	}
	it := &f.Epic
	if i >= 0 {
		it = &f.Items[i]
	}
	if s.If != nil {
		if err := s.If(*it, f.Epic.ID); err != nil {
			return nil, nil, err
		}
	}
	return f, it, nil
}

// NoItemError means nothing is called ID, as far as whoever asks may know.
type NoItemError struct{ ID string }

func (e *NoItemError) Error() string { return "no item " + e.ID }

// ArchivedError means the item ID was archived: its id stays spent, and what is
// left of it is its line in the archive.
type ArchivedError struct{ ID string }

func (e *ArchivedError) Error() string {
	return e.ID + " is archived; its text is in the project's archive, which an export holds"
}

// DeletedError means the item ID is in its project's trash. With is the epic
// it went there with, if it did.
type DeletedError struct{ ID, With, By, At string }

func (e *DeletedError) Error() string {
	with, back := "", e.ID
	if e.With != "" {
		with, back = " with its epic "+e.With, e.With
	}
	return fmt.Sprintf("%s was deleted%s by %s on %s; restore %s from the project's trash, or with taskroll restore %s", e.ID, with, e.By, e.At[:min(len(e.At), len(time.DateOnly))], back, back)
}

// SetStatus moves an item through the workflow. Reaching done stamps the
// ship date (day, today when empty); reaching done or dropped stamps who
// closed it and when. Reopening clears all three, since a reopened item has
// neither shipped nor closed.
func (s *Store) SetStatus(id, status, day string) (Item, error) {
	if !slices.Contains(Statuses, status) {
		return Item{}, fmt.Errorf("status %q is not one of %s", status, strings.Join(Statuses, ", "))
	}
	if day == "" {
		day = s.Today()
	}
	if !dayShape.MatchString(day) {
		return Item{}, fmt.Errorf("date %q is not YYYY-MM-DD", day)
	}
	return s.Update(id, func(it *Item) error {
		if it.Type == TypeEpic {
			return fmt.Errorf("%s is an epic; its status is its items'", it.ID)
		}
		wasOpen := it.Open()
		it.Status = status
		it.Done = ""
		if status == StatusDone {
			it.Done = day
		}
		switch {
		case !it.Open() && wasOpen:
			it.ClosedAt, it.ClosedBy = s.Stamp(), s.by()
		case it.Open():
			it.ClosedAt, it.ClosedBy = "", Person{}
		}
		return nil
	})
}

// comment is a remark the acting user makes now. Only a tracker of format 2
// keeps the time of day: the records of format 1 have no place for it.
func (s *Store) comment(body string) Comment {
	now := s.now()
	c := Comment{Date: now.Format(time.DateOnly), Author: s.by(), Body: body}
	if s.keyed {
		c.At = now.UTC().Format(time.RFC3339)
	}
	return c
}

// Comment adds a dated remark by the acting user.
func (s *Store) Comment(id, body string) (Item, error) {
	body = strings.TrimSpace(body)
	if body == "" {
		return Item{}, fmt.Errorf("a comment needs a body")
	}
	if s.keyed {
		if err := checkTyped(body); err != nil {
			return Item{}, err
		}
	}
	return s.Update(id, func(it *Item) error {
		it.Comments = append(it.Comments, s.comment(body))
		return nil
	})
}

// Created stamps a new record with when and by whom.
func (s *Store) Created(it *Item) {
	it.CreatedAt, it.CreatedBy = s.Stamp(), s.by()
}
