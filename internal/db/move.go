package db

import (
	"bytes"
	"cmp"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/hvish/taskroll"
)

var archiveName = regexp.MustCompile(`^[0-9]{4}-Q[1-4]\.jsonl$`)

// Imported is what Import did.
type Imported struct {
	Items  int
	IDs    [][2]string // the old and the new id of each item, when they changed
	People []ImportedPerson
	Signed []Signed // what is signed with the name of a user here, and now theirs
}

// Import copies the tracker directory at dir into a new project. One of
// format 2 keeps its ids and must have the key; one of format 1 is numbered
// anew, and every mention of an old id follows. An empty name keeps the one
// the tracker has.
//
// A task goes to the account of its assignee's name if the rule lets that use
// the project.
//
// It is one transaction. Before it is committed the project is read back and
// must give the same records, with the ids mapped back where they changed;
// then ready, if given, sees the result and can still refuse it. dir is only
// read.
func (d *DB) Import(key, dir, name string, may Access, ready func(Imported) error) (res Imported, err error) {
	key = taskroll.ProjectKey(key)
	if err := taskroll.CheckKey(key); err != nil {
		return res, err
	}
	if err := checkFiles(dir); err != nil {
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
	for _, f := range src.files {
		f.Epic.Order = "" // which the order of the files says, and here a rank
	}
	res.IDs = src.ids
	was, old := p.Unfit(s.Files), map[string]string{}
	for _, id := range src.ids {
		old[id[1]] = id[0]
	}
	if err := newlyUnfit(settings, src.files, func(id string) bool { return was[id] != nil || was[old[id]] != nil }); err != nil {
		return res, fmt.Errorf("with the new ids in place, %w", err)
	}
	for _, f := range src.files {
		res.Items += len(f.Items)
	}
	err = d.write(func(tx *sql.Tx) error {
		in, err := addProject(tx, key, settings)
		if err != nil {
			return err
		}
		if res.People, res.Signed, err = link(tx, src.files, func(user int) bool { return may(user, key) }); err != nil {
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
	highest := ""
	for id := range used {
		if key, n, ok := taskroll.Keyed(id); ok && key == p.Settings.Key && n > src.last {
			src.last, highest = n, id
		}
	}
	if src.last > taskroll.MaxNumber {
		return fmt.Errorf("the tracker says it gave out %s, which no tracker reaches by counting, and the numbers after it would run out; find where it is written and correct it", highest)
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
	maps.DeleteFunc(archived, func(id string, _ bool) bool { return taskroll.Prefix(id) != p.Settings.Key })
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
	// What came from another project is found by the id it had there. That is
	// what a comment says, so it counts only if the id is spent and leads to
	// nothing: one that a project here, this one included, could still give out
	// was never this item's.
	for _, f := range src.files {
		for _, it := range f.Items {
			for _, c := range it.Comments {
				if former, ok := taskroll.FormerID(c); ok {
					key, n, _ := taskroll.Keyed(former)
					if _, err := tx.Exec(`INSERT OR IGNORE INTO issued (key, item) SELECT ?, id FROM item WHERE key = ?
						AND NOT EXISTS (SELECT 1 FROM project WHERE key = ? AND next <= ?)`, former, it.ID, key, n); err != nil {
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

// maxFile bounds a file that is read whole, far above any tracker's.
const maxFile = 256 << 20

// checkFiles refuses a tracker directory in which something is not a plain
// file or directory: a link would copy what it points to into the project.
func checkFiles(dir string) error {
	check := func(path string, wantDir bool) error {
		st, err := os.Lstat(path)
		switch {
		case errors.Is(err, os.ErrNotExist):
			return nil
		case err != nil:
			return err
		case wantDir && !st.IsDir():
			return fmt.Errorf("%s is not a directory", path)
		case !wantDir && !st.Mode().IsRegular():
			return fmt.Errorf("%s is not a regular file", path)
		case !wantDir && st.Size() > maxFile:
			return fmt.Errorf("%s is larger than %d MiB", path, maxFile>>20)
		}
		return nil
	}
	if err := check(filepath.Join(dir, taskroll.SettingsFile), false); err != nil {
		return err
	}
	for _, sub := range []string{taskroll.DataDir(dir), filepath.Join(dir, "archive")} {
		if err := check(sub, true); err != nil {
			return err
		}
		entries, err := os.ReadDir(sub)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		for _, e := range entries {
			if sub == taskroll.DataDir(dir) && filepath.Ext(e.Name()) != ".jsonl" {
				continue // which nothing reads
			}
			if err := check(filepath.Join(sub, e.Name()), false); err != nil {
				return err
			}
		}
	}
	return nil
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

// snapshot is all a project holds, at one moment.
type snapshot struct {
	key, settings string
	files         []*taskroll.File
	archives      []archiveFile
	last          int // the highest number given out
}

func (d *DB) snapshot(tx *sql.Tx, p project) (*snapshot, error) {
	c, err := d.load(tx, p)
	if err != nil {
		return nil, err
	}
	hidden := map[string]map[string]bool{}
	if err := trashed(tx, hidden); err != nil {
		return nil, err
	}
	withoutRefs(c.files, hidden)
	if err := c.sayOrder(tx); err != nil {
		return nil, err
	}
	s := &snapshot{key: p.key, settings: p.settings, files: c.files}
	if err := tx.QueryRow(`SELECT next - 1 FROM project WHERE id = ?`, p.id).Scan(&s.last); err != nil {
		return nil, err
	}
	rows, err := tx.Query(`SELECT name, line FROM archive WHERE project = ? ORDER BY id`, p.id)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var name, line string
		if err := rows.Scan(&name, &line); err != nil {
			return nil, err
		}
		i := slices.IndexFunc(s.archives, func(a archiveFile) bool { return a.name == name })
		if i < 0 {
			i, s.archives = len(s.archives), append(s.archives, archiveFile{name: name})
		}
		s.archives[i].lines = append(s.archives[i].lines, line)
	}
	return s, rows.Err()
}

// sayOrder writes into the epics' records which order they are in, unless it
// is that of their numbers, which needs no saying. The items of an epic are in
// the order of their lines.
func (c *contents) sayOrder(tx *sql.Tx) error {
	epics := slices.DeleteFunc(slices.Clone(c.files), func(f *taskroll.File) bool { return !f.IsEpic() })
	if slices.IsSortedFunc(epics, func(a, b *taskroll.File) int { return cmp.Compare(a.Number(), b.Number()) }) {
		return nil
	}
	for _, f := range epics {
		if err := tx.QueryRow(`SELECT rank FROM file WHERE id = ?`, c.names[filepath.Base(f.Path)]).Scan(&f.Epic.Order); err != nil {
			return err
		}
	}
	return nil
}

// write makes the tracker directory dir, which must not exist.
func (s *snapshot) write(dir string) error {
	if err := os.Mkdir(dir, 0o700); err != nil {
		return err
	}
	if err := os.MkdirAll(taskroll.DataDir(dir), 0o755); err != nil {
		return err
	}
	if err := taskroll.WriteFileAtomic(filepath.Join(dir, taskroll.SettingsFile), []byte(s.settings)); err != nil {
		return err
	}
	for _, f := range s.files {
		f.Path = filepath.Join(taskroll.DataDir(dir), filepath.Base(f.Path))
		if err := f.Save(); err != nil {
			return err
		}
	}
	for _, a := range s.archives {
		if err := a.write(dir); err != nil {
			return err
		}
	}
	p, err := taskroll.OpenProject(dir)
	if err != nil {
		return err
	}
	if err := s.spend(p); err != nil {
		return err
	}
	return p.Refresh()
}

// spend adds a line to the archive when the last number given out is in
// nothing the export holds, as one in the trash is not. Whoever counts on from
// the export takes the number after the highest it finds there.
func (s *snapshot) spend(p *taskroll.Project) error {
	last := fmt.Sprintf("%s-%d", s.key, s.last)
	if _, _, ok := taskroll.Find(s.files, last); ok || s.last == 0 {
		return nil
	}
	used, err := p.UsedIDs()
	if err != nil {
		return err
	}
	for id := range used {
		if key, n, ok := taskroll.Keyed(id); ok && key == s.key && n >= s.last {
			return nil
		}
	}
	now := time.Now().UTC()
	line, err := json.Marshal(taskroll.ArchiveRecord{
		ID: last, Kind: taskroll.TypeEpic, Title: "Deleted; the number stays spent",
		ArchivedAt: "deleted", ArchivedOn: now.Format(time.DateOnly), Source: "trash", Meta: map[string]string{},
	})
	if err != nil {
		return err
	}
	a := archiveFile{name: fmt.Sprintf("%d-Q%d.jsonl", now.Year(), (int(now.Month())-1)/3+1)}
	if i := slices.IndexFunc(s.archives, func(have archiveFile) bool { return have.name == a.name }); i >= 0 {
		a = s.archives[i]
	}
	a.lines = append(a.lines, string(line))
	return a.write(p.Dir)
}

func (a archiveFile) write(dir string) error {
	if err := os.MkdirAll(filepath.Join(dir, "archive"), 0o755); err != nil {
		return err
	}
	return taskroll.WriteFileAtomic(filepath.Join(dir, "archive", a.name), []byte(strings.Join(a.lines, "\n")+"\n"))
}

// Export writes a project as a tracker directory at dir, which must not
// exist: the records, the archive, the settings and every generated file, as
// a repository would have them.
func (d *DB) Export(key, dir string) error {
	var s *snapshot
	err := d.read(func(tx *sql.Tx) error {
		p, err := projectOf(tx, key)
		if err != nil {
			return err
		}
		s, err = d.snapshot(tx, p)
		return err
	})
	if err != nil {
		return err
	}
	return s.write(dir)
}

// ExportAll writes every project as Export does, each to a directory of its
// key in dir, and returns the keys. All of it is of one moment, so a task on
// its way from one project to another is in exactly one of them.
func (d *DB) ExportAll(dir string) ([]string, error) {
	var all []*snapshot
	err := d.read(func(tx *sql.Tx) error {
		in, err := projects(tx)
		if err != nil {
			return err
		}
		for _, p := range in {
			s, err := d.snapshot(tx, p)
			if err != nil {
				return err
			}
			all = append(all, s)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if err := os.Mkdir(dir, 0o700); err != nil {
		return nil, err
	}
	var keys []string
	for _, s := range all {
		if err := s.write(filepath.Join(dir, s.key)); err != nil {
			return keys, err
		}
		keys = append(keys, s.key)
	}
	return keys, nil
}

func projectOf(tx *sql.Tx, key string) (project, error) {
	all, err := projects(tx)
	if err != nil {
		return project{}, err
	}
	i := slices.IndexFunc(all, func(p project) bool { return p.key == taskroll.ProjectKey(key) })
	if i < 0 {
		return project{}, &NoProjectError{key}
	}
	return all[i], nil
}

// Settings returns a project's settings, as its taskroll.json would be.
func (d *DB) Settings(key string) (raw []byte, err error) {
	err = d.read(func(tx *sql.Tx) error {
		p, err := projectOf(tx, key)
		raw = []byte(p.settings)
		return err
	})
	return raw, err
}

// SetSettings replaces a project's settings. It refuses them when a record
// that the present ones allow would no longer pass.
func (d *DB) SetSettings(key string, raw []byte) error {
	return d.write(func(tx *sql.Tx) error {
		p, err := projectOf(tx, key)
		if err != nil {
			return err
		}
		settings, err := taskroll.ReplacementSettings(raw, p.key)
		if err != nil {
			return err
		}
		c, err := d.load(tx, p)
		if err != nil {
			return err
		}
		was, err := unfit([]byte(p.settings), c.files)
		if err != nil {
			return err
		}
		if err := newlyUnfit(settings, c.files, func(id string) bool { return was[id] != nil }); err != nil {
			return err
		}
		_, err = tx.Exec(`UPDATE project SET settings = ? WHERE id = ?`, string(settings), p.id)
		return err
	})
}

func unfit(settings []byte, files []*taskroll.File) (map[string]error, error) {
	p, err := taskroll.NewProject(settings, nil)
	if err != nil {
		return nil, err
	}
	return p.Unfit(files), nil
}

// newlyUnfit names the records settings do not allow, but for those that did
// not pass before either.
func newlyUnfit(settings []byte, files []*taskroll.File, before func(id string) bool) error {
	bad, err := unfit(settings, files)
	if err != nil {
		return err
	}
	var found []string
	for _, f := range files {
		for _, it := range f.Items {
			if bad[it.ID] != nil && !before(it.ID) {
				found = append(found, bad[it.ID].Error())
			}
		}
	}
	if len(found) == 0 {
		return nil
	}
	return fmt.Errorf("%d record(s) would no longer pass the settings: %s", len(found), firstOf(found))
}

// firstOf joins the first few of a list that may be long.
func firstOf(found []string) string {
	if more := len(found) - 5; more > 0 {
		found = append(found[:5:5], fmt.Sprintf("and %d more", more))
	}
	return strings.Join(found, "; ")
}
