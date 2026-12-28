package web

import (
	"cmp"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/hvish/taskroll"
)

// change is an edit of one value: what the page showed when it began, and
// what it is to become.
type change[T any] struct {
	From T `json:"from"`
	To   T `json:"to"`
}

type editRequest struct {
	// Project takes the item to another project, to the epic Epic names there.
	Project     *change[string]   `json:"project,omitempty"`
	Epic        *change[string]   `json:"epic,omitempty"`
	Title       *change[string]   `json:"title,omitempty"`
	Description *change[string]   `json:"description,omitempty"`
	Intro       *change[string]   `json:"intro,omitempty"` // an epic's text
	Size        *change[string]   `json:"size,omitempty"`
	Component   *change[string]   `json:"component,omitempty"`
	Assignee    *change[string]   `json:"assignee,omitempty"` // by their handles
	Labels      *change[[]string] `json:"labels,omitempty"`
	Depends     *change[[]string] `json:"depends,omitempty"`
}

// staleError refuses an edit of a value that somebody has changed since the
// page read it.
type staleError struct{ id, what string }

func (e *staleError) Error() string {
	return fmt.Sprintf("somebody changed the %s of %s while you were editing; nothing was saved", e.what, e.id)
}

// edit turns the request into the edit the command line makes, with args as
// the log of changes spells it.
func (q editRequest) edit() (e taskroll.Edit, args []string) {
	text := func(flag string, c *change[string], to **string) {
		if c != nil {
			*to = &c.To
			args = append(args, "--"+flag+"="+c.To)
		}
	}
	list := func(flag string, c *change[[]string], to *taskroll.ListEdit) {
		if c == nil {
			return
		}
		for _, v := range c.From {
			if !slices.Contains(c.To, v) {
				to.Remove = append(to.Remove, v)
				args = append(args, "--remove-"+flag+"="+v)
			}
		}
		for _, v := range c.To {
			if !slices.Contains(c.From, v) {
				to.Add = append(to.Add, v)
				args = append(args, "--add-"+flag+"="+v)
			}
		}
	}
	if q.Project != nil {
		args = append(args, "--project="+q.Project.To)
	}
	if q.Epic != nil {
		e.Epic = q.Epic.To
		args = append(args, "--epic="+q.Epic.To)
	}
	text("title", q.Title, &e.Title)
	text("description", q.Description, &e.Description)
	text("intro", q.Intro, &e.Intro)
	text("size", q.Size, &e.Size)
	text("component", q.Component, &e.Component)
	if q.Assignee != nil {
		e.Assignee = &q.Assignee.To // the log says who that is; see edit
	}
	list("label", q.Labels, &e.Labels)
	list("depends", q.Depends, &e.Depends)
	e.If = q.fresh
	return e, args
}

// fresh runs under the tracker's lock, so nothing changes between it and
// the write.
func (q editRequest) fresh(it taskroll.Item, epic string) error {
	if it.Type == taskroll.TypeEpic && q != (editRequest{Title: q.Title, Intro: q.Intro}) {
		return fmt.Errorf("%s is an epic; only its title and description change", it.ID)
	}
	for _, c := range []struct {
		what  string
		stale bool
	}{
		{"project", q.Project != nil && !strings.EqualFold(q.Project.From, keyOf(it.ID))},
		{"epic", q.Epic != nil && !strings.EqualFold(q.Epic.From, epic)},
		{"title", q.Title != nil && q.Title.From != it.Title},
		{"description", q.Description != nil && q.Description.From != it.Description},
		{"description", q.Intro != nil && q.Intro.From != it.Intro},
		{"size", q.Size != nil && q.Size.From != it.Size},
		{"component", q.Component != nil && q.Component.From != it.Component},
		{"assignee", q.Assignee != nil && q.Assignee.From != it.Assignee.Handle()},
		{"labels", q.Labels != nil && !slices.Equal(q.Labels.From, it.Labels)},
		{"dependencies", q.Depends != nil && !slices.Equal(q.Depends.From, it.Depends)},
	} {
		if c.stale {
			return &staleError{it.ID, c.what}
		}
	}
	return nil
}

// assigneeArg says in the log who a task was given to: by name and number, or
// when that was refused, by what was asked for.
func assigneeArg(asked string, it taskroll.Item) string {
	if p := it.Assignee; p.ID != 0 {
		return "--assignee=" + p.Name + p.Handle()
	}
	return "--assignee=" + cmp.Or(asked, "none")
}

func (s *Server) edit(w http.ResponseWriter, r *http.Request) {
	var req editRequest
	if err := decode(r, &req); err != nil {
		fail(w, http.StatusBadRequest, err)
		return
	}
	if req == (editRequest{}) {
		fail(w, http.StatusBadRequest, errors.New("the edit changes nothing"))
		return
	}
	if req.Epic != nil && req.Epic.To == "" {
		fail(w, http.StatusUnprocessableEntity, errors.New("a task needs an epic"))
		return
	}
	if req.Project != nil && req.Epic == nil {
		fail(w, http.StatusUnprocessableEntity, errors.New("choose an epic in the other project"))
		return
	}
	e, args := req.edit()
	args = append([]string{"edit", r.PathValue("id")}, args...)
	if req.Assignee != nil {
		args = append(args, assigneeArg(req.Assignee.To, taskroll.Item{}))
	}
	s.change(w, r, func(p *taskroll.Project, id string) (it taskroll.Item, err error) {
		if req.Project != nil {
			it, err = s.of(r).Move(who(r).actor, id, req.Project.To, e)
		} else {
			it, err = p.Edit(who(r).actor, id, e)
		}
		if err == nil && req.Assignee != nil {
			args[len(args)-1] = assigneeArg(req.Assignee.To, it)
		}
		return it, err
	}, args...)
}
