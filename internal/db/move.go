package db

import (
	"bytes"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/hvish/taskroll"
)

var archiveName = regexp.MustCompile(`^[0-9]{4}-Q[1-4]\.jsonl$`)

// Import copies the tracker directory at dir into a new project. It is one
// transaction, and before it is committed the project is read back and must
// give the same records, archive and settings; dir is only read.
func (d *DB) Import(key, dir string) (items int, err error) {
	if err := CheckKey(key); err != nil {
		return 0, err
	}
	p, err := taskroll.OpenProject(dir)
	if err != nil {
		return 0, err
	}
	if !p.Initialised() {
		return 0, fmt.Errorf("%s holds no tracker", dir)
	}
	unlock, err := taskroll.Lock(dir)
	if err != nil {
		return 0, err
	}
	defer unlock()
	s, err := p.Load() // checks what spans files, which reading one does not
	if err != nil {
		return 0, err
	}
	archives, err := readArchives(dir)
	if err != nil {
		return 0, err
	}
	settings, err := os.ReadFile(filepath.Join(dir, taskroll.SettingsFile))
	if errors.Is(err, os.ErrNotExist) {
		// No file means the first format's defaults, which must not change
		// with the version of taskroll that reads them.
		settings = []byte("{}\n")
	} else if err != nil {
		return 0, err
	}
	err = d.write(func(tx *sql.Tx) error {
		project, err := addProject(tx, key, string(settings))
		if err != nil {
			return err
		}
		if err := save(tx, project, taskroll.Change{Files: s.Files}, map[string]stored{}, map[string]int64{}); err != nil {
			return err
		}
		for _, a := range archives {
			if err := save(tx, project, taskroll.Change{Archive: a.name, Lines: a.lines}, nil, nil); err != nil {
				return err
			}
		}
		back, _, _, err := load(tx, project)
		if err != nil {
			return err
		}
		return same(s.Files, back)
	})
	if err != nil {
		return 0, err
	}
	for _, f := range s.Files {
		items += len(f.Items)
	}
	return items, nil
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
	var project int64
	var settings string
	type archived struct{ name, line string }
	var files []*taskroll.File
	var lines []archived
	// One transaction, so the export is one moment's state.
	err := d.write(func(tx *sql.Tx) error {
		err := tx.QueryRow(`SELECT id, settings FROM project WHERE key = ?`, key).Scan(&project, &settings)
		if errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("no project %s", key)
		}
		if err != nil {
			return err
		}
		if files, _, _, err = load(tx, project); err != nil {
			return err
		}
		rows, err := tx.Query(`SELECT name, line FROM archive WHERE project = ? ORDER BY id`, project)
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
