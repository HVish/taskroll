// Package db keeps a server's projects in one SQLite database. All its SQL
// is here, so another database would replace this package and nothing else.
package db

import (
	"bytes"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"

	_ "modernc.org/sqlite" // the driver, in Go alone: the server is one static binary

	"github.com/hvish/taskroll"
)

// FileName is the database in a server's data directory.
const FileName = "taskroll.db"

// ErrNone means there is no database, which is never made on the fly: with
// the wrong directory mounted that would look like every task being gone.
var ErrNone = errors.New("no database")

// appID marks the file as ours, and tells it from any other SQLite file.
const appID = 0x7461736b // "task"

// migrations take a database from one version to the next; its user_version
// counts the ones it has had. One that has been released never changes.
//
// An item's row id is its permanent identity: the key people see may change,
// the row id does not, and it is never used again. record is the item as a
// line of the JSONL files has it, which is what is read back; the columns
// beside it are for finding it.
var migrations = []string{`
CREATE TABLE project (
	id       INTEGER PRIMARY KEY AUTOINCREMENT,
	key      TEXT NOT NULL UNIQUE,
	settings TEXT NOT NULL
) STRICT;
CREATE TABLE file (
	id      INTEGER PRIMARY KEY AUTOINCREMENT,
	project INTEGER NOT NULL REFERENCES project (id),
	name    TEXT NOT NULL,
	UNIQUE (project, name)
) STRICT;
CREATE TABLE item (
	id       INTEGER PRIMARY KEY AUTOINCREMENT,
	project  INTEGER NOT NULL REFERENCES project (id),
	file     INTEGER NOT NULL REFERENCES file (id),
	position INTEGER NOT NULL,
	key      TEXT NOT NULL,
	record   TEXT NOT NULL CHECK (json_valid(record)),
	UNIQUE (project, key)
) STRICT;
CREATE INDEX item_file ON item (file, position);
CREATE TABLE archive (
	id      INTEGER PRIMARY KEY AUTOINCREMENT,
	project INTEGER NOT NULL REFERENCES project (id),
	name    TEXT NOT NULL,
	line    TEXT NOT NULL
) STRICT;
CREATE INDEX archive_project ON archive (project, id);
`}

// DB is an open database.
type DB struct{ sql *sql.DB }

// Open opens the database in dir.
func Open(dir string) (*DB, error) {
	file := filepath.Join(dir, FileName)
	st, err := os.Stat(file)
	if errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("%w in %s", ErrNone, dir)
	}
	if err != nil {
		return nil, err
	}
	if st.Size() == 0 {
		return nil, fmt.Errorf("%s is empty: restore it from a backup", file)
	}
	return open(file)
}

// Create makes an empty database in dir, which must have none.
func Create(dir string) (*DB, error) {
	file := filepath.Join(dir, FileName)
	// Made here rather than by SQLite, so it is never readable by others.
	f, err := os.OpenFile(file, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return nil, err
	}
	if err := f.Close(); err != nil {
		return nil, err
	}
	return open(file)
}

func open(file string) (*DB, error) {
	abs, err := filepath.Abs(file)
	if err != nil {
		return nil, err
	}
	// A rollback journal rather than a write-ahead log: the database is one
	// file between writes, and a backup can read it from a read-only mount.
	// Every commit is on the disk before it is reported.
	opts := url.Values{"_txlock": {"immediate"}, "_pragma": {
		"busy_timeout(10000)", "journal_mode(DELETE)", "synchronous(EXTRA)", "fullfsync(1)", "foreign_keys(1)", "trusted_schema(0)",
	}}
	s, err := sql.Open("sqlite", (&url.URL{Scheme: "file", Path: filepath.ToSlash(abs), RawQuery: opts.Encode()}).String())
	if err != nil {
		return nil, err
	}
	d := &DB{s}
	if err := d.migrate(); err != nil {
		_ = s.Close()
		return nil, fmt.Errorf("%s: %w", file, err)
	}
	return d, nil
}

// Close closes the database.
func (d *DB) Close() error { return d.sql.Close() }

// write runs fn in a transaction, which holds the write lock from its start.
func (d *DB) write(fn func(tx *sql.Tx) error) error {
	tx, err := d.sql.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }() // a no-op once committed
	if err := fn(tx); err != nil {
		return err
	}
	return tx.Commit()
}

func (d *DB) migrate() error {
	return d.write(func(tx *sql.Tx) error {
		var app, have, tables int
		if err := tx.QueryRow(`SELECT (SELECT application_id FROM pragma_application_id), (SELECT user_version FROM pragma_user_version), (SELECT count(*) FROM sqlite_schema)`).Scan(&app, &have, &tables); err != nil {
			return err
		}
		if app != appID && tables > 0 {
			return errors.New("this is not a taskroll database")
		}
		if have > len(migrations) {
			return fmt.Errorf("a newer taskroll wrote this database (version %d, this build knows %d); upgrade taskroll", have, len(migrations))
		}
		if have == len(migrations) {
			return nil
		}
		for _, m := range migrations[have:] {
			if _, err := tx.Exec(m); err != nil {
				return err
			}
		}
		_, err := tx.Exec(fmt.Sprintf(`PRAGMA application_id = %d; PRAGMA user_version = %d`, appID, len(migrations)))
		return err
	})
}

var keyShape = regexp.MustCompile(`^[A-Z][A-Z0-9]{1,9}$`)

// CheckKey says whether key can name a project.
func CheckKey(key string) error {
	if !keyShape.MatchString(key) {
		return fmt.Errorf("project key %q must be 2 to 10 capital letters and digits, starting with a letter, e.g. SHOP", key)
	}
	return nil
}

// Keys lists the projects' keys.
func (d *DB) Keys() ([]string, error) {
	return texts(d.sql.Query(`SELECT key FROM project ORDER BY key`))
}

func texts(rows *sql.Rows, err error) ([]string, error) {
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// NewProject adds an empty project with the settings a new tracker gets.
func (d *DB) NewProject(key string) error {
	if err := CheckKey(key); err != nil {
		return err
	}
	settings, err := taskroll.DefaultSettingsFile(taskroll.CurrentFormat)
	if err != nil {
		return err
	}
	return d.write(func(tx *sql.Tx) error {
		_, err := addProject(tx, key, string(settings)+"\n")
		return err
	})
}

func addProject(tx *sql.Tx, key, settings string) (int64, error) {
	var n int
	if err := tx.QueryRow(`SELECT count(*) FROM project WHERE key = ?`, key).Scan(&n); err != nil {
		return 0, err
	}
	if n > 0 {
		return 0, fmt.Errorf("there is a project %s already", key)
	}
	res, err := tx.Exec(`INSERT INTO project (key, settings) VALUES (?, ?)`, key, settings)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// Project opens the project with that key.
func (d *DB) Project(key string) (*taskroll.Project, error) {
	var id int64
	var settings string
	err := d.sql.QueryRow(`SELECT id, settings FROM project WHERE key = ?`, key).Scan(&id, &settings)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("no project %s", key)
	}
	if err != nil {
		return nil, err
	}
	return taskroll.NewProject([]byte(settings), &records{d, id})
}

// records is one project's, as taskroll.Records.
type records struct {
	db      *DB
	project int64
}

type querier interface {
	Query(query string, args ...any) (*sql.Rows, error)
}

// stored is what the database holds of a project's items, by key, for a
// write to compare with.
type stored struct {
	id, file, position int64
	record             string
}

// load reads a project's files. One query, so it is one moment's state.
func load(q querier, project int64) ([]*taskroll.File, map[string]stored, map[string]int64, error) {
	rows, err := q.Query(`SELECT file.id, file.name, item.id, item.position, item.key, item.record
		FROM file LEFT JOIN item ON item.file = file.id
		WHERE file.project = ? ORDER BY file.id, item.position`, project)
	if err != nil {
		return nil, nil, nil, err
	}
	defer func() { _ = rows.Close() }()
	items, ids := map[string]stored{}, map[string]int64{}
	var names []string
	lines := map[string]*bytes.Buffer{}
	for rows.Next() {
		var file int64
		var name string
		var id, position sql.NullInt64
		var key, record sql.NullString
		if err := rows.Scan(&file, &name, &id, &position, &key, &record); err != nil {
			return nil, nil, nil, err
		}
		if _, ok := ids[name]; !ok {
			ids[name], lines[name] = file, &bytes.Buffer{}
			names = append(names, name)
		}
		if id.Valid {
			items[key.String] = stored{id.Int64, file, position.Int64, record.String}
			lines[name].WriteString(record.String + "\n")
		}
	}
	if err := rows.Err(); err != nil {
		return nil, nil, nil, err
	}
	var files []*taskroll.File
	for _, name := range names {
		// The same reading, and the same checks, as a file's.
		f, err := taskroll.Decode(filepath.Join(taskroll.DataDir(""), name), lines[name].Bytes())
		if err != nil {
			return nil, nil, nil, err
		}
		files = append(files, f)
	}
	taskroll.SortFiles(files)
	return files, items, ids, nil
}

func (r *records) Load() ([]*taskroll.File, error) {
	files, _, _, err := load(r.db.sql, r.project)
	return files, err
}

func (r *records) Archived() ([]string, error) {
	return texts(r.db.sql.Query(`SELECT line FROM archive WHERE project = ? ORDER BY id`, r.project))
}

func (r *records) Write(fn func(files []*taskroll.File) (taskroll.Change, error)) error {
	return r.db.write(func(tx *sql.Tx) error {
		files, items, ids, err := load(tx, r.project)
		if err != nil {
			return err
		}
		c, err := fn(files)
		if err != nil {
			return err
		}
		return save(tx, r.project, c, items, ids)
	})
}

// save writes a change. Only rows that differ are written, and an item keeps
// its row wherever it moves.
func save(tx *sql.Tx, project int64, c taskroll.Change, items map[string]stored, ids map[string]int64) error {
	changed, kept := map[int64]bool{}, map[string]bool{}
	for _, f := range c.Files {
		name := path.Base(filepath.ToSlash(f.Path))
		file, ok := ids[name]
		if !ok {
			res, err := tx.Exec(`INSERT INTO file (project, name) VALUES (?, ?)`, project, name)
			if err != nil {
				return err
			}
			if file, err = res.LastInsertId(); err != nil {
				return err
			}
			ids[name] = file
		}
		changed[file] = true
		last := int64(-1)
		for _, it := range f.Records() {
			if err := it.Validate(); err != nil {
				return err
			}
			raw, err := taskroll.Encode(&taskroll.File{Items: []taskroll.Item{it}})
			if err != nil {
				return err
			}
			record := strings.TrimSuffix(string(raw), "\n")
			if kept[it.ID] {
				return fmt.Errorf("%s is given twice", it.ID)
			}
			kept[it.ID] = true
			have, ok := items[it.ID]
			// Positions only have to rise, so taking one out moves none.
			position := last + 1
			if ok && have.file == file && have.position > last {
				position = have.position
			}
			last = position
			switch {
			case !ok:
				_, err = tx.Exec(`INSERT INTO item (project, file, position, key, record) VALUES (?, ?, ?, ?, ?)`, project, file, position, it.ID, record)
			case have.file != file || have.position != position || have.record != record:
				_, err = tx.Exec(`UPDATE item SET file = ?, position = ?, record = ? WHERE id = ?`, file, position, record, have.id)
			}
			if err != nil {
				return err
			}
		}
	}
	for key, have := range items {
		if changed[have.file] && !kept[key] {
			if _, err := tx.Exec(`DELETE FROM item WHERE id = ?`, have.id); err != nil {
				return err
			}
		}
	}
	for _, line := range c.Lines {
		if _, err := tx.Exec(`INSERT INTO archive (project, name, line) VALUES (?, ?, ?)`, project, c.Archive, line); err != nil {
			return err
		}
	}
	return nil
}
