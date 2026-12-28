package db

import (
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/hvish/taskroll"
)

// Access says whether an account may see a project and change it.
type Access func(account, project string) bool

// View is the database as one account may see it. Every read and every change
// goes through one, and it asks its rule each time, so nothing else has to
// remember to. A project the account may not see is answered for as if it did
// not exist. What such a project does to the others still counts: work that
// waits for one of its items is blocked, and is not told by what.
type View struct {
	db  *DB
	may func(key string) bool
	// Link is an item's permanent link.
	Link func(id string) string
}

// For returns the view of an account under a rule.
func (d *DB) For(account string, may Access) *View {
	return &View{db: d, may: func(key string) bool { return may(account, key) }}
}

// NoProjectError is a project that does not exist, as far as the account may
// know.
type NoProjectError struct{ Key string }

func (e *NoProjectError) Error() string {
	if e.Key == "" {
		return "name a project"
	}
	return "no project " + e.Key
}

// scope is what a transaction has found out about the projects.
type scope struct {
	v    *View
	tx   *sql.Tx
	seen []project       // the ones the account may see
	hide map[string]bool // the keys of the others
}

func (v *View) scope(tx *sql.Tx) (*scope, error) {
	all, err := projects(tx)
	if err != nil {
		return nil, err
	}
	s := &scope{v: v, tx: tx, hide: map[string]bool{}}
	for _, p := range all {
		if v.may(p.key) {
			s.seen = append(s.seen, p)
		} else {
			s.hide[p.key] = true
		}
	}
	return s, nil
}

func (v *View) read(fn func(s *scope) error) error {
	return v.db.read(func(tx *sql.Tx) error {
		s, err := v.scope(tx)
		if err != nil {
			return err
		}
		return fn(s)
	})
}

func (v *View) write(fn func(s *scope) error) error {
	return v.db.write(func(tx *sql.Tx) error {
		s, err := v.scope(tx)
		if err != nil {
			return err
		}
		return fn(s)
	})
}

func (s *scope) project(key string) (project, error) {
	for _, p := range s.seen {
		if p.key == taskroll.ProjectKey(key) {
			return p, nil
		}
	}
	return project{}, &NoProjectError{key}
}

func (s *scope) sees(id int64) bool {
	return slices.ContainsFunc(s.seen, func(p project) bool { return p.id == id })
}

func (s *scope) seesKey(key string) bool {
	return slices.ContainsFunc(s.seen, func(p project) bool { return p.key == key })
}

// open makes a project whose records are read and written through the view.
func (v *View) open(p project) (*taskroll.Project, error) {
	out, err := taskroll.NewProject([]byte(p.settings), &records{v, p.key, p.settings})
	if err != nil {
		return nil, fmt.Errorf("project %s: %w", p.key, err)
	}
	if v.Link != nil {
		out.Link = func(it taskroll.Item) string { return v.Link(it.ID) }
	}
	return out, nil
}

// Project opens the project with that key.
func (v *View) Project(key string) (out *taskroll.Project, err error) {
	err = v.read(func(s *scope) error {
		p, err := s.project(key)
		if err != nil {
			return err
		}
		out, err = v.open(p)
		return err
	})
	return out, err
}

// Projects opens every project, in the order of their keys.
func (v *View) Projects() (out []*taskroll.Project, err error) {
	err = v.read(func(s *scope) error {
		out, err = v.openAll(s.seen)
		return err
	})
	return out, err
}

func (v *View) openAll(all []project) ([]*taskroll.Project, error) {
	out := make([]*taskroll.Project, 0, len(all))
	for _, p := range all {
		o, err := v.open(p)
		if err != nil {
			return nil, err
		}
		out = append(out, o)
	}
	return out, nil
}

// NewProject adds an empty project.
func (v *View) NewProject(key, name string) error {
	key = taskroll.ProjectKey(key)
	settings, err := settingsOf(nil, key, name)
	if err != nil {
		return err
	}
	return v.write(func(s *scope) error {
		_, err := addProject(s.tx, key, settings)
		return err
	})
}

// Rename gives a project another name. Its key stays.
func (v *View) Rename(key, name string) error {
	return v.write(func(s *scope) error {
		p, err := s.project(key)
		if err != nil {
			return err
		}
		settings, err := settingsOf([]byte(p.settings), p.key, name)
		if err != nil {
			return err
		}
		_, err = s.tx.Exec(`UPDATE project SET settings = ? WHERE id = ?`, string(settings), p.id)
		return err
	})
}

func settingsOf(raw []byte, key, name string) ([]byte, error) {
	if err := taskroll.CheckKey(key); err != nil {
		return nil, err
	}
	if name = strings.TrimSpace(name); name == "" {
		return nil, errors.New("a project needs a name")
	}
	return taskroll.KeyedSettings(raw, key, name)
}

// Index reads one project, or with no key, or ALL, every one, for querying.
// It returns the projects it read as well.
func (v *View) Index(key string) (x *taskroll.Index, in []*taskroll.Project, err error) {
	err = v.read(func(s *scope) error {
		from := s.seen
		if key != "" && taskroll.ProjectKey(key) != taskroll.AllProjects {
			p, err := s.project(key)
			if err != nil {
				return err
			}
			from = []project{p}
		}
		if in, err = v.openAll(from); err != nil {
			return err
		}
		var files []*taskroll.File
		for _, p := range from {
			c, err := v.db.load(s.tx, p)
			if err != nil {
				return err
			}
			files = append(files, c.files...)
		}
		if err := taskroll.Check(files); err != nil {
			return err
		}
		links, hidden, err := s.links(from)
		if err != nil {
			return err
		}
		s.strip(files, hidden)
		x = taskroll.LinkedIndex(files, links)
		return nil
	})
	return x, in, err
}

// find is the item an id leads to, by its present id or a former one.
func (s *scope) find(id string) (now string, project int64, archived bool, err error) {
	err = s.tx.QueryRow(`SELECT item.key, item.project, item.file IS NULL FROM issued JOIN item ON item.id = issued.item WHERE issued.key = ?`,
		strings.ToUpper(id)).Scan(&now, &project, &archived)
	if errors.Is(err, sql.ErrNoRows) || err == nil && !s.sees(project) {
		return "", 0, false, &taskroll.NoItemError{ID: id}
	}
	return now, project, archived, err
}

// On runs fn on the project that holds the item id leads to, with the id it
// has now.
func (v *View) On(id string, fn func(p *taskroll.Project, id string) error) error {
	for last := ""; ; {
		var p *taskroll.Project
		var now string
		err := v.read(func(s *scope) error {
			var in int64
			var archived bool
			var err error
			if now, in, archived, err = s.find(id); err != nil {
				return err
			}
			if archived {
				return &taskroll.ArchivedError{ID: now}
			}
			for _, have := range s.seen {
				if have.id == in {
					p, err = v.open(have)
				}
			}
			return err
		})
		if err != nil {
			return err
		}
		err = fn(p, now)
		// It moved between the two; it is found again under its new id.
		if gone := (*taskroll.NoItemError)(nil); !errors.As(err, &gone) || now == last {
			return err
		}
		last = now
	}
}

// Move edits an item as Project.Edit does, and takes it to an epic of
// another project when the project key is another than its own.
func (v *View) Move(actor, id, key string, e taskroll.Edit) (it taskroll.Item, err error) {
	err = v.On(id, func(p *taskroll.Project, id string) error {
		if p.Settings.Key == taskroll.ProjectKey(key) {
			it, err = p.Edit(actor, id, e)
			return err
		}
		if e.Epic == "" {
			return fmt.Errorf("name the epic in %s to move %s to", taskroll.ProjectKey(key), id)
		}
		return v.write(func(s *scope) error {
			it, err = s.move(actor, id, p.Settings.Key, key, e)
			return err
		})
	})
	return it, err
}

func (s *scope) move(actor, id, fromKey, toKey string, e taskroll.Edit) (taskroll.Item, error) {
	fail := func(err error) (taskroll.Item, error) { return taskroll.Item{}, err }
	from, err := s.writing(fromKey)
	if err != nil {
		return fail(err)
	}
	to, err := s.writing(toKey)
	if err != nil {
		return fail(err)
	}
	it, left, joined, err := from.open.Transfer(actor, &from.Writing, to.open, &to.Writing, id, e)
	if err != nil {
		return fail(err)
	}
	// The row goes first, so that neither save takes it for new or gone.
	row := from.have.items[id]
	if _, err := s.tx.Exec(`UPDATE item SET project = ?, key = ? WHERE id = ?`, to.project.id, it.ID, row.id); err != nil {
		return fail(err)
	}
	if err := issue(s.tx, it.ID, row.id); err != nil {
		return fail(err)
	}
	delete(from.have.items, id)
	to.have.items[it.ID] = row
	if raw, ok := from.raw[id]; ok { // hidden goes by the id raw has
		to.raw[it.ID], to.hidden[id] = raw, from.hidden[id]
	}
	if err := to.save(taskroll.Change{Files: []*taskroll.File{joined}}); err != nil {
		return fail(err)
	}
	if err := from.save(taskroll.Change{Files: []*taskroll.File{left}}); err != nil {
		return fail(err)
	}
	return it, redirect(s.tx, id, it.ID)
}

// redirect has whatever depends on an item, or closes it, name it by its new
// id, in every project.
func redirect(tx *sql.Tx, from, to string) error {
	rows, err := tx.Query(`SELECT DISTINCT item.id, item.record FROM ref JOIN item ON item.id = ref.item WHERE ref.key = ? AND item.file IS NOT NULL`, from)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	records := map[int64]string{}
	for rows.Next() {
		var id int64
		var record string
		if err := rows.Scan(&id, &record); err != nil {
			return err
		}
		records[id] = record
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for id, record := range records {
		f, err := taskroll.Decode("record", []byte(record))
		if err != nil {
			return err
		}
		it := f.Items[0]
		for _, refs := range [][]string{it.Depends, it.Closes} {
			for i, r := range refs {
				if named, ok := taskroll.KeyedRef(r); ok && named == from {
					refs[i] = to + strings.TrimPrefix(strings.TrimSpace(r), from)
				}
			}
		}
		if record, err = encode(it); err != nil {
			return err
		}
		if _, err := tx.Exec(`UPDATE item SET record = ? WHERE id = ?`, record, id); err != nil {
			return err
		}
		if err := saveRefs(tx, id, it); err != nil {
			return err
		}
	}
	return nil
}

// links reads what connects the items of some projects to the rest. hidden
// are the references, by item, to what the account may not see.
func (s *scope) links(in []project) (links taskroll.Links, hidden map[string]map[string]bool, err error) {
	links = taskroll.Links{Items: map[string]taskroll.Link{}, Dependents: map[string][]string{}, Unseen: map[string]bool{}, Former: map[string][]string{}}
	hidden = map[string]map[string]bool{}
	ids := make([]string, len(in))
	for i, p := range in {
		ids[i] = strconv.FormatInt(p.id, 10)
	}
	here := strings.Join(ids, ", ")
	rows := func(query string, scan func(*sql.Rows) error) error {
		if err != nil {
			return err
		}
		r, err := s.tx.Query(strings.ReplaceAll(query, "@here", here))
		if err != nil {
			return err
		}
		defer func() { _ = r.Close() }()
		for r.Next() {
			if err := scan(r); err != nil {
				return err
			}
		}
		return r.Err()
	}
	hide := func(item, ref string, waits bool) {
		if hidden[item] == nil {
			hidden[item] = map[string]bool{}
		}
		hidden[item][ref] = true
		if waits {
			links.Unseen[item] = true
		}
	}
	err = rows(`SELECT item.key, ref.key, ref.depends, target.key, target.project, target.open
		FROM item JOIN ref ON ref.item = item.id JOIN issued ON issued.key = ref.key JOIN item target ON target.id = issued.item
		WHERE item.project IN (@here) AND item.file IS NOT NULL
		AND (target.project NOT IN (@here) OR target.file IS NULL OR target.key <> ref.key)`, func(r *sql.Rows) error {
		var item, ref, target string
		var project int64
		var depends, open bool
		if err := r.Scan(&item, &ref, &depends, &target, &project, &open); err != nil {
			return err
		}
		if s.sees(project) {
			links.Items[ref] = taskroll.Link{ID: target, Open: open}
			return nil
		}
		hide(item, ref, depends && open)
		return nil
	})
	// One that leads nowhere can still name such a project.
	err = rows(`SELECT item.key, ref.key, ref.depends FROM item JOIN ref ON ref.item = item.id
		WHERE item.project IN (@here) AND item.file IS NOT NULL AND NOT EXISTS (SELECT 1 FROM issued WHERE key = ref.key)`, func(r *sql.Rows) error {
		var item, ref string
		var depends bool
		if err := r.Scan(&item, &ref, &depends); err != nil {
			return err
		}
		if s.hide[taskroll.Prefix(ref)] {
			hide(item, ref, depends)
		}
		return nil
	})
	err = rows(`SELECT target.key, item.key, item.project
		FROM item target JOIN issued ON issued.item = target.id JOIN ref ON ref.key = issued.key JOIN item ON item.id = ref.item
		WHERE target.project IN (@here) AND ref.depends AND item.project NOT IN (@here) AND item.file IS NOT NULL ORDER BY item.id`, func(r *sql.Rows) error {
		var target, item string
		var project int64
		if err := r.Scan(&target, &item, &project); err != nil {
			return err
		}
		if s.sees(project) {
			links.Dependents[target] = append(links.Dependents[target], item)
		}
		return nil
	})
	err = rows(`SELECT item.key, issued.key FROM item JOIN issued ON issued.item = item.id
		WHERE item.project IN (@here) AND item.file IS NOT NULL AND issued.key <> item.key ORDER BY issued.key`, func(r *sql.Rows) error {
		var item, former string
		if err := r.Scan(&item, &former); err != nil {
			return err
		}
		if s.seesKey(taskroll.Prefix(former)) {
			links.Former[item] = append(links.Former[item], former)
		}
		return nil
	})
	return links, hidden, err
}

// strip takes out of files what names a project the account may not see.
func (s *scope) strip(files []*taskroll.File, hidden map[string]map[string]bool) {
	if len(s.hide) == 0 {
		return
	}
	strip := func(it *taskroll.Item) {
		if refs := hidden[it.ID]; refs != nil {
			it.Depends, it.Closes = slices.DeleteFunc(it.Depends, unseen(refs)), slices.DeleteFunc(it.Closes, unseen(refs))
		}
		for i, c := range it.Comments {
			it.Comments[i] = taskroll.WithoutProject(c, s.seesKey)
		}
	}
	for _, f := range files {
		strip(&f.Epic)
		for i := range f.Items {
			strip(&f.Items[i])
		}
	}
}

func unseen(refs map[string]bool) func(string) bool {
	return func(entry string) bool {
		id, ok := taskroll.KeyedRef(entry)
		return ok && refs[id]
	}
}

// writing is a write to one project in progress.
type writing struct {
	taskroll.Writing
	s       *scope
	project project
	open    *taskroll.Project
	have    *contents
	hidden  map[string]map[string]bool
	raw     map[string]taskroll.Item // the items as they are, where strip took something out
}

func (s *scope) writing(key string) (*writing, error) {
	p, err := s.project(key)
	if err != nil {
		return nil, err
	}
	w := &writing{s: s, project: p, raw: map[string]taskroll.Item{}}
	if w.open, err = s.v.open(p); err != nil {
		return nil, err
	}
	if w.have, err = s.v.db.load(s.tx, p); err != nil {
		return nil, err
	}
	if len(s.hide) > 0 {
		if _, w.hidden, err = s.links([]project{p}); err != nil {
			return nil, err
		}
		for _, f := range w.have.files {
			for _, it := range f.Records() {
				it.Depends, it.Closes, it.Comments = slices.Clone(it.Depends), slices.Clone(it.Closes), slices.Clone(it.Comments)
				w.raw[it.ID] = it
			}
		}
		s.strip(w.have.files, w.hidden)
	}
	w.Writing = taskroll.Writing{
		Files: w.have.files,
		Next:  func() (string, error) { return nextID(s.tx, p) },
		Find: func(id string) (string, bool) {
			now, _, _, err := s.find(id)
			return now, err == nil
		},
	}
	return w, nil
}

// save writes a change, with what the account was not shown put back.
func (w *writing) save(c taskroll.Change) error {
	for _, f := range c.Files {
		w.restore(&f.Epic)
		for i := range f.Items {
			w.restore(&f.Items[i])
		}
	}
	return w.s.v.db.save(w.s.tx, w.project, c, w.have)
}

// recheck holds a change to the settings as they are now, where they changed
// after the project was opened.
func (w *writing) recheck(files []*taskroll.File) error {
	bad := w.open.Unfit(files)
	for _, f := range files {
		for _, it := range f.Items {
			record, err := encode(it)
			if err != nil {
				return err
			}
			if bad[it.ID] != nil && w.have.items[it.ID].record != record {
				return bad[it.ID]
			}
		}
	}
	return nil
}

func (w *writing) restore(it *taskroll.Item) {
	raw, ok := w.raw[it.ID]
	if !ok {
		return
	}
	copy(it.Comments, raw.Comments) // which are only ever added to
	refs := w.hidden[raw.ID]
	for _, l := range []struct {
		to  *[]string
		was []string
	}{{&it.Depends, raw.Depends}, {&it.Closes, raw.Closes}} {
		for i, entry := range l.was {
			if unseen(refs)(entry) {
				*l.to = slices.Insert(*l.to, min(i, len(*l.to)), entry)
			}
		}
	}
}

// records is one project's, as taskroll.Records.
type records struct {
	v             *View
	key, settings string // the settings the project was opened with
}

func (r *records) Load() (files []*taskroll.File, links taskroll.Links, err error) {
	err = r.v.read(func(s *scope) error {
		p, err := s.project(r.key)
		if err != nil {
			return err
		}
		c, err := r.v.db.load(s.tx, p)
		if err != nil {
			return err
		}
		var hidden map[string]map[string]bool
		if links, hidden, err = s.links([]project{p}); err != nil {
			return err
		}
		s.strip(c.files, hidden)
		files = c.files
		return nil
	})
	return files, links, err
}

func (r *records) Write(fn func(w *taskroll.Writing) (taskroll.Change, error)) error {
	return r.v.write(func(s *scope) error {
		w, err := s.writing(r.key)
		if err != nil {
			return err
		}
		c, err := fn(&w.Writing)
		if err != nil {
			return err
		}
		if r.settings != w.project.settings {
			if err := w.recheck(c.Files); err != nil {
				return err
			}
		}
		return w.save(c)
	})
}
