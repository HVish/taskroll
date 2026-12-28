package db

import (
	"bytes"
	"database/sql"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/hvish/taskroll"
)

var archiveName = regexp.MustCompile(`^[0-9]{4}-Q[1-4]\.jsonl$`)

// Imported is what Import did.
type Imported struct {
	Items int
	IDs   [][2]string // the old and the new id of each item, when they changed
}

// Import copies the tracker directory at dir into a new project. One of
// format 2 keeps its ids and must have the key; one of format 1 is numbered
// anew, and every mention of an old id follows. An empty name keeps the one
// the tracker has.
//
// It is one transaction. Before it is committed the project is read back and
// must give the same records, with the ids mapped back where they changed;
// then ready, if given, sees the result and can still refuse it. dir is only
// read.
func (d *DB) Import(key, dir, name string, ready func(Imported) error) (res Imported, err error) {
	if err := taskroll.CheckKey(key); err != nil {
		return res, err
	}
	p, err := taskroll.OpenProject(dir)
	if err != nil {
		return res, err
	}
	if !p.Initialised() {
		return res, fmt.Errorf("%s holds no tracker", dir)
	}
	if have := p.Settings.Key; have != "" && have != key {
		return res, fmt.Errorf("%s is numbered by the key %s and keeps its ids; import it as %s", dir, have, have)
	}
	unlock, err := taskroll.Lock(dir)
	if err != nil {
		return res, err
	}
	defer unlock()
	s, err := p.Load() // checks what spans files, which reading one does not
	if err != nil {
		return res, err
	}
	archives, err := readArchives(dir)
	if err != nil {
		return res, err
	}
	raw, err := os.ReadFile(filepath.Join(dir, taskroll.SettingsFile))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return res, err
	}
	if name == "" && s.Settings.Name == "" {
		name = key
	}
	settings, err := taskroll.KeyedSettings(raw, key, name)
	if err != nil {
		return res, err
	}
	src := &source{files: s.Files, archives: archives}
	if p.Settings.Key == "" {
		if src, err = renumber(key, src); err != nil {
			return res, err
		}
	} else if err := src.readArchived(p); err != nil {
		return res, err
	}
	res.IDs = src.ids
	for _, f := range src.files {
		res.Items += len(f.Items)
	}
	err = d.write(func(tx *sql.Tx) error {
		in, err := addProject(tx, key, settings)
		if err != nil {
			return err
		}
		if err := d.fill(tx, in, src); err != nil {
			return err
		}
		back, err := d.load(tx, in)
		if err != nil {
			return err
		}
		if err := same(src.files, back.files); err != nil {
			return err
		}
		if err := settle(tx); err != nil {
			return err
		}
		if ready == nil {
			return nil
		}
		return ready(res)
	})
	return res, err
}

// source is what an import puts into a project.
type source struct {
	files    []*taskroll.File
	archives []archiveFile
	archived []string // ids of archived items that have no record
	last     int      // the highest number given out
	ids      [][2]string
}

// readArchived finds what a tracker of format 2 has given out besides the
// ids of its records.
func (src *source) readArchived(p *taskroll.Project) error {
	used, err := p.UsedIDs()
	if err != nil {
		return err
	}
	for id := range used {
		if key, n, ok := taskroll.Keyed(id); ok && key == p.Settings.Key {
			src.last = max(src.last, n)
		}
	}
	archived, err := p.ArchivedIDs()
	if err != nil {
		return err
	}
	for _, f := range src.files {
		for _, it := range f.Records() {
			delete(archived, it.ID)
		}
	}
	src.archived = slices.Sorted(maps.Keys(archived))
	return nil
}

// settle has every reference name the id an item goes by now, as a move
// does: the parts of an export can come back in any order.
func settle(tx *sql.Tx) error {
	rows, err := tx.Query(`SELECT DISTINCT ref.key, item.key FROM ref JOIN issued ON issued.key = ref.key JOIN item ON item.id = issued.item WHERE item.key <> ref.key`)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	var moved [][2]string
	for rows.Next() {
		var m [2]string
		if err := rows.Scan(&m[0], &m[1]); err != nil {
			return err
		}
		moved = append(moved, m)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for _, m := range moved {
		if err := redirect(tx, m[0], m[1]); err != nil {
			return err
		}
	}
	return nil
}

func (d *DB) fill(tx *sql.Tx, p project, src *source) error {
	ids := slices.Clone(src.archived)
	for _, f := range src.files {
		for _, it := range f.Records() {
			ids = append(ids, it.ID)
		}
	}
	for _, id := range ids {
		var spent bool
		if err := tx.QueryRow(`SELECT EXISTS (SELECT 1 FROM issued WHERE key = ?)`, id).Scan(&spent); err != nil {
			return err
		}
		if spent {
			return fmt.Errorf("%s already leads to an item here that came from another project of the key %s", id, p.key)
		}
	}
	if err := d.save(tx, p, taskroll.Change{Files: src.files}, &contents{names: map[string]int64{}}); err != nil {
		return err
	}
	for _, a := range src.archives {
		if err := d.save(tx, p, taskroll.Change{Archive: a.name, Lines: a.lines}, &contents{}); err != nil {
			return err
		}
	}
	for _, id := range src.archived {
		if _, err := addItem(tx, p, id, stored{}); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(`UPDATE project SET next = ? WHERE id = ?`, src.last+1, p.id); err != nil {
		return err
	}
	// What came from another project is found by the id it had there, unless
	// that project is here and the id with it.
	for _, f := range src.files {
		for _, it := range f.Items {
			for _, c := range it.Comments {
				if former, ok := taskroll.FormerID(c); ok {
					if _, err := tx.Exec(`INSERT OR IGNORE INTO issued (key, item) SELECT ?, id FROM item WHERE key = ?`, former, it.ID); err != nil {
						return err
					}
				}
			}
		}
	}
	return nil
}

// same reports a difference between two readings of a project's files.
func same(want, have []*taskroll.File) error {
	if len(want) != len(have) {
		return fmt.Errorf("the copy has %d files, not %d", len(have), len(want))
	}
	for i := range want {
		a, err := taskroll.Encode(want[i])
		if err != nil {
			return err
		}
		b, err := taskroll.Encode(have[i])
		if err != nil {
			return err
		}
		if !bytes.Equal(a, b) || filepath.Base(want[i].Path) != filepath.Base(have[i].Path) {
			return fmt.Errorf("the copy of %s differs", want[i].Path)
		}
	}
	return nil
}

type archiveFile struct {
	name  string
	lines []string
}

// readArchives reads dir's archive. A file it would have to leave behind is
// an error rather than a silent loss.
func readArchives(dir string) ([]archiveFile, error) {
	problems, err := taskroll.ValidateArchive(dir)
	if err != nil {
		return nil, err
	}
	if len(problems) > 0 {
		return nil, fmt.Errorf("the archive does not read: %s", problems[0])
	}
	entries, err := os.ReadDir(filepath.Join(dir, "archive"))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []archiveFile
	for _, e := range entries {
		if !archiveName.MatchString(e.Name()) {
			return nil, fmt.Errorf("archive/%s is not a quarter's file, such as 2026-Q4.jsonl, and would be left behind", e.Name())
		}
		raw, err := os.ReadFile(filepath.Join(dir, "archive", e.Name()))
		if err != nil {
			return nil, err
		}
		a := archiveFile{name: e.Name()}
		for line := range strings.SplitSeq(string(raw), "\n") {
			if strings.TrimSpace(line) != "" {
				a.lines = append(a.lines, line)
			}
		}
		out = append(out, a)
	}
	return out, nil
}

// Export writes a project as a tracker directory at dir, which must not
// exist: the records, the archive, the settings and every generated file, as
// a repository would have them.
func (d *DB) Export(key, dir string) error {
	var settings string
	type archived struct{ name, line string }
	var files []*taskroll.File
	var lines []archived
	// One transaction, so the export is one moment's state.
	err := d.read(func(tx *sql.Tx) error {
		all, err := projects(tx)
		if err != nil {
			return err
		}
		i := slices.IndexFunc(all, func(p project) bool { return p.key == key })
		if i < 0 {
			return &NoProjectError{key}
		}
		settings = all[i].settings
		c, err := d.load(tx, all[i])
		if err != nil {
			return err
		}
		files = c.files
		rows, err := tx.Query(`SELECT name, line FROM archive WHERE project = ? ORDER BY id`, all[i].id)
		if err != nil {
			return err
		}
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			var a archived
			if err := rows.Scan(&a.name, &a.line); err != nil {
				return err
			}
			lines = append(lines, a)
		}
		return rows.Err()
	})
	if err != nil {
		return err
	}
	if err := os.Mkdir(dir, 0o700); err != nil {
		return err
	}
	if err := os.MkdirAll(taskroll.DataDir(dir), 0o755); err != nil {
		return err
	}
	if err := taskroll.WriteFileAtomic(filepath.Join(dir, taskroll.SettingsFile), []byte(settings)); err != nil {
		return err
	}
	for _, f := range files {
		f.Path = filepath.Join(taskroll.DataDir(dir), filepath.Base(f.Path))
		if err := f.Save(); err != nil {
			return err
		}
	}
	for len(lines) > 0 {
		name := lines[0].name
		var b strings.Builder
		for _, a := range lines {
			if a.name == name {
				b.WriteString(a.line + "\n")
			}
		}
		lines = slices.DeleteFunc(lines, func(a archived) bool { return a.name == name })
		if err := os.MkdirAll(filepath.Join(dir, "archive"), 0o755); err != nil {
			return err
		}
		if err := taskroll.WriteFileAtomic(filepath.Join(dir, "archive", name), []byte(b.String())); err != nil {
			return err
		}
	}
	p, err := taskroll.OpenProject(dir)
	if err != nil {
		return err
	}
	return p.Refresh()
}
