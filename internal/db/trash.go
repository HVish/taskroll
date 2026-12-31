package db

import (
	"database/sql"
	"fmt"
	"time"

	"github.com/hvish/taskroll"
)

// Deleted is one thing in the trash: an item, or an epic and the tasks that
// went with it.
type Deleted struct {
	ID      string `json:"id"`
	Type    string `json:"type"`
	Title   string `json:"title"`
	Project string `json:"project"`
	Tasks   int    `json:"tasks,omitempty"` // how many went with the epic
	Epic    string `json:"epic,omitempty"`  // the one a task goes back to
	// Held says that epic is in the trash too, and has to come back first.
	Held bool   `json:"held,omitempty"`
	At   string `json:"at"` // RFC 3339, UTC
	By   string `json:"by"`
}

// deleted is the answer for an item in the trash.
func (s *scope) deleted(f found) error {
	e := &taskroll.DeletedError{ID: f.key}
	if err := s.tx.QueryRow(`SELECT deletion.at, ifnull(person.name, deletion.by), item.key FROM deletion JOIN item ON item.id = deletion.item LEFT JOIN person ON person.id = deletion.person WHERE deletion.id = ?`, f.deletion).Scan(&e.At, &e.By, &e.With); err != nil {
		return err
	}
	if e.With == e.ID {
		e.With = ""
	}
	return e
}

// trashed adds the references to what is in the trash to hidden, by the item
// that has them: nothing waits for such an item, and nothing shows that it
// did, until it is restored.
func trashed(tx *sql.Tx, hidden map[string]map[string]bool) error {
	// CROSS JOIN keeps the order: from the trash, which is small.
	rows, err := tx.Query(`SELECT item.key, ref.key
		FROM item target CROSS JOIN issued ON issued.item = target.id CROSS JOIN ref ON ref.key = issued.key CROSS JOIN item ON item.id = ref.item
		WHERE target.deletion IS NOT NULL AND item.deletion IS NULL AND item.file IS NOT NULL`)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var item, ref string
		if err := rows.Scan(&item, &ref); err != nil {
			return err
		}
		hideRef(hidden, item, ref)
	}
	return rows.Err()
}

func hideRef(hidden map[string]map[string]bool, item, ref string) {
	if hidden[item] == nil {
		hidden[item] = map[string]bool{}
	}
	hidden[item][ref] = true
}

// Delete puts an item in the trash, and with an epic the tasks it has.
// confirm sees how many those are, once nothing else can change them, and can
// still refuse.
func (v *View) Delete(actor, id string, confirm func(it taskroll.Item, tasks int) error) (out Deleted, err error) {
	err = v.write(func(s *scope) error {
		f, err := s.live(id)
		if err != nil {
			return err
		}
		c, err := v.db.load(s.tx, f.project)
		if err != nil {
			return err
		}
		file, i, ok := taskroll.Find(c.files, f.key)
		if !ok {
			return &taskroll.NoItemError{ID: id}
		}
		if file.Epic.Archived != "" {
			return &taskroll.ArchivedError{ID: file.Epic.ID}
		}
		out = Deleted{Project: f.project.key, Epic: file.Epic.ID, By: actor, At: time.Now().UTC().Format(time.RFC3339)}
		it := file.Epic
		if i >= 0 {
			it = file.Items[i]
		} else {
			out.Tasks, out.Epic = len(file.Items), ""
		}
		out.ID, out.Type, out.Title = it.ID, it.Type, it.Title
		if err := confirm(it, out.Tasks); err != nil {
			return err
		}
		res, err := s.tx.Exec(`INSERT INTO deletion (item, at, by, person) VALUES (?1, ?2, iif(?4 = 0, ?3, ''), nullif(?4, 0))`, f.id, out.At, out.By, v.user)
		if err != nil {
			return err
		}
		deletion, err := res.LastInsertId()
		if err != nil {
			return err
		}
		if i < 0 {
			_, err = s.tx.Exec(`UPDATE item SET deletion = ? WHERE file = ? AND deletion IS NULL`, deletion, f.file)
			return err
		}
		if _, err := s.tx.Exec(`UPDATE item SET deletion = ? WHERE id = ?`, deletion, f.id); err != nil {
			return err
		}
		return s.reopen(f)
	})
	return out, err
}

// reopen works out again whether an epic owes work, after what is in its file
// has changed.
func (s *scope) reopen(f found) error {
	c, err := s.v.db.load(s.tx, f.project)
	if err != nil {
		return err
	}
	if err := taskroll.Check(c.files); err != nil {
		return err
	}
	if file, _, ok := taskroll.Find(c.files, c.epics[f.file]); ok && file.IsEpic() {
		_, err = s.tx.Exec(`UPDATE item SET open = ? WHERE key = ?`, file.EpicOpen(), file.Epic.ID)
	}
	return err
}

// Restore takes an item out of the trash, and with an epic the tasks that
// went there with it. Each is where it was, with all it had.
func (v *View) Restore(id string) (out Deleted, err error) {
	err = v.write(func(s *scope) error {
		f, err := s.find(id)
		if err != nil {
			return err
		}
		out.Project = f.project.key
		if f.deletion == 0 {
			if _, err := s.live(id); err != nil {
				return err
			}
			return fmt.Errorf("%s is not in the trash", f.key)
		}
		all, err := s.trash([]project{f.project}, f.id)
		if err != nil {
			return err
		}
		if len(all) == 0 { // it went with its epic
			return s.deleted(f)
		}
		if out = all[0]; out.Held {
			return fmt.Errorf("%s belongs to the epic %s, which is in the trash too; restore %s first", out.ID, out.Epic, out.Epic)
		}
		c, err := v.db.load(s.tx, f.project)
		if err != nil {
			return err
		}
		if epic, _, ok := taskroll.Find(c.files, c.epics[f.file]); ok && epic.Epic.Archived != "" {
			return fmt.Errorf("%s belongs to the epic %s, which has been archived at %s since and takes no tasks", out.ID, epic.Epic.ID, epic.Epic.Archived)
		}
		if _, err := s.tx.Exec(`UPDATE item SET deletion = NULL WHERE deletion = ?`, f.deletion); err != nil {
			return err
		}
		if _, err := s.tx.Exec(`DELETE FROM deletion WHERE id = ?`, f.deletion); err != nil {
			return err
		}
		return s.reopen(f)
	})
	return out, err
}

// Trash lists what is in the trash of one project, or with no key, or ALL, of
// every one, the last deleted first.
func (v *View) Trash(key string) (out []Deleted, err error) {
	err = v.read(func(s *scope) error {
		in := s.seen
		if key != "" && taskroll.ProjectKey(key) != taskroll.AllProjects {
			p, err := s.project(key)
			if err != nil {
				return err
			}
			in = []project{p}
		}
		out, err = s.trash(in, 0)
		return err
	})
	return out, err
}

// trash is what was deleted in some projects, or only the row item. An epic is
// the item without a rank in its file.
func (s *scope) trash(in []project, item int64) ([]Deleted, error) {
	keys := map[int64]string{}
	for _, p := range in {
		keys[p.id] = p.key
	}
	rows, err := s.tx.Query(`SELECT item.project, item.key, item.record ->> '$.type', item.record ->> '$.title', deletion.at, ifnull(person.name, deletion.by),
			(SELECT count(*) FROM item too WHERE too.deletion = deletion.id) - 1, ifnull(epic.key, ''), epic.deletion IS NOT NULL
		FROM deletion JOIN item ON item.id = deletion.item
		LEFT JOIN person ON person.id = deletion.person
		LEFT JOIN item epic ON epic.file = item.file AND epic.rank = '' AND epic.id <> item.id
		WHERE ?1 IN (0, item.id) ORDER BY deletion.id DESC`, item)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []Deleted{}
	for rows.Next() {
		var d Deleted
		var in int64
		if err := rows.Scan(&in, &d.ID, &d.Type, &d.Title, &d.At, &d.By, &d.Tasks, &d.Epic, &d.Held); err != nil {
			return nil, err
		}
		if d.Project = keys[in]; d.Project != "" {
			out = append(out, d)
		}
	}
	return out, rows.Err()
}

// Holds is how much is in a project.
type Holds struct {
	Epics    int `json:"epics"`
	Tasks    int `json:"tasks"`
	Entries  int `json:"entries"` // items of its collections, which are in no epic
	Trashed  int `json:"trashed"`
	Archived int `json:"archived"`
}

// Holds counts what is in a project.
func (v *View) Holds(key string) (h Holds, err error) {
	err = v.read(func(s *scope) error {
		p, err := s.project(key)
		if err != nil {
			return err
		}
		h, err = holds(s.tx, p)
		return err
	})
	return h, err
}

func holds(tx *sql.Tx, p project) (h Holds, err error) {
	err = tx.QueryRow(`SELECT count(*) FILTER (WHERE at = 'epic'), count(*) FILTER (WHERE at IN ('task', 'bug')), count(*) FILTER (WHERE at NOT IN ('epic', 'task', 'bug', '-trash', '-archive')),
			count(*) FILTER (WHERE at = '-trash'), count(*) FILTER (WHERE at = '-archive')
		FROM (SELECT CASE WHEN deletion IS NOT NULL THEN '-trash' WHEN file IS NULL OR record ->> '$.archived' IS NOT NULL THEN '-archive' ELSE record ->> '$.type' END AS at
			FROM item WHERE project = ?)`, p.id).Scan(&h.Epics, &h.Tasks, &h.Entries, &h.Trashed, &h.Archived)
	return h, err
}

// Board is a view for the board, where a person is. It alone can delete a
// project: a command only ever gets a View, and there is no way from one to a
// Board, because agents run commands with a person's token.
type Board struct{ *View }

// Board returns the board's view of an account under a rule.
func (d *DB) Board(user int, may Access) Board { return Board{d.For(user, may)} }

// DeleteProject deletes a project and all it holds, for good, and says how
// much that was. typed is the key as somebody typed it to confirm.
//
// The key and every id under it can be given out again. So nothing may be left
// that has one: a task that went to another project stays there without its
// former ids here, and what other projects' items name of this one is taken
// out. The other way round, a former id of another project whose item is gone
// leads nowhere and stays spent.
func (b Board) DeleteProject(key, typed string) (h Holds, err error) {
	err = b.write(func(s *scope) error {
		p, err := s.project(key)
		if err != nil {
			return err
		}
		if taskroll.ProjectKey(typed) != p.key {
			return fmt.Errorf("type the key %s to delete the project", p.key)
		}
		if h, err = holds(s.tx, p); err != nil {
			return err
		}
		// References name what an item is called now, so all of those to an
		// item here have the key.
		if err := settle(s.tx); err != nil {
			return err
		}
		ids := p.key + "-*"
		if err := rewriteRefs(s.tx, `ref.key GLOB ?`, ids, func(id string) string {
			if taskroll.Prefix(id) == p.key {
				return ""
			}
			return id
		}); err != nil {
			return err
		}
		for _, q := range []struct {
			sql string
			arg any
		}{
			{`DELETE FROM ref WHERE key GLOB ?`, ids}, // what is archived elsewhere
			{`DELETE FROM ref WHERE item IN (SELECT id FROM item WHERE project = ?)`, p.id},
			{`DELETE FROM issued WHERE key GLOB ?`, ids},
			{`UPDATE issued SET item = NULL WHERE item IN (SELECT id FROM item WHERE project = ?)`, p.id},
			{`UPDATE item SET deletion = NULL WHERE project = ?`, p.id},
			{`DELETE FROM deletion WHERE item IN (SELECT id FROM item WHERE project = ?)`, p.id},
			{`DELETE FROM archive WHERE project = ?`, p.id},
			{`DELETE FROM item WHERE project = ?`, p.id},
			{`DELETE FROM file WHERE project = ?`, p.id},
			{`DELETE FROM project WHERE id = ?`, p.id},
		} {
			if _, err := s.tx.Exec(q.sql, q.arg); err != nil {
				return err
			}
		}
		// Of a project that is not here, nobody counts the ids.
		_, err = s.tx.Exec(`DELETE FROM issued WHERE item IS NULL AND substr(key, 1, instr(key, '-') - 1) NOT IN (SELECT key FROM project)`)
		return err
	})
	if err == nil { // only memory: a row is decoded again when its record differs
		b.db.mu.Lock()
		clear(b.db.decoded)
		b.db.mu.Unlock()
	}
	return h, err
}
