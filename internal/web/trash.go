package web

import (
	"fmt"
	"net/http"

	"github.com/hvish/taskroll"
	"github.com/hvish/taskroll/internal/db"
)

// deleteItem puts an item in the trash. With an epic go the tasks it has, as
// many as whoever asks was shown.
func (s *Server) deleteItem(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Tasks int `json:"tasks"`
	}
	if err := decode(r, &req); err != nil {
		fail(w, http.StatusBadRequest, err)
		return
	}
	var gone db.Deleted
	key := ""
	all := s.of(r)
	err := all.On(r.PathValue("id"), func(p *taskroll.Project, id string) (err error) {
		key = p.Settings.Key
		gone, err = all.Delete(who(r).actor, id, func(it taskroll.Item, tasks int) error {
			if tasks != req.Tasks {
				return fmt.Errorf("%s has %d tasks now, not %d; nothing was deleted", it.ID, tasks, req.Tasks)
			}
			return nil
		})
		return err
	})
	s.note(r, key, err, "delete", r.PathValue("id"), fmt.Sprintf("tasks=%d", req.Tasks))
	writeDeleted(w, gone, err)
}

func (s *Server) restoreItem(w http.ResponseWriter, r *http.Request) {
	back, err := s.of(r).Restore(r.PathValue("id"))
	s.note(r, back.Project, err, "restore", r.PathValue("id"), fmt.Sprintf("tasks=%d", back.Tasks))
	writeDeleted(w, back, err)
}

func writeDeleted(w http.ResponseWriter, d db.Deleted, err error) {
	if err != nil {
		unprocessable(w, err)
		return
	}
	writeJSON(w, http.StatusOK, d)
}

func (s *Server) trash(w http.ResponseWriter, r *http.Request) {
	all, err := s.of(r).Trash(projectOf(r))
	if err != nil {
		failed(w, err)
		return
	}
	writeJSON(w, http.StatusOK, all)
}

func (s *Server) holds(w http.ResponseWriter, r *http.Request) {
	h, err := s.of(r).Holds(r.PathValue("key"))
	if err != nil {
		failed(w, err)
		return
	}
	writeJSON(w, http.StatusOK, h)
}

// deleteProject deletes a project for good. The request carries the key as
// the person typed it. Only the board has this: see db.Board.
func (s *Server) deleteProject(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Typed string `json:"typed"`
	}
	if err := decode(r, &req); err != nil {
		fail(w, http.StatusBadRequest, err)
		return
	}
	key := taskroll.ProjectKey(r.PathValue("key"))
	h, err := s.of(r).DeleteProject(key, req.Typed)
	s.note(r, key, err, "project", "delete", key, fmt.Sprintf("epics=%d", h.Epics), fmt.Sprintf("tasks=%d", h.Tasks), fmt.Sprintf("entries=%d", h.Entries),
		fmt.Sprintf("trashed=%d", h.Trashed), fmt.Sprintf("archived=%d", h.Archived))
	if err != nil {
		unprocessable(w, err)
		return
	}
	writeJSON(w, http.StatusOK, h)
}
