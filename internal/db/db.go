// Package db keeps a server's projects in one SQLite database. All its SQL
// is here, so another database would replace this package and nothing else.
package db

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"maps"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"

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
// An item's row id is its permanent identity: the key people see changes
// when it moves to another project, the row id does not, and it is never used
// again. record is the item as a line of the JSONL files has it, which is
// what is read back; the columns beside it are for finding it.
//
// An archived item keeps its row without a file. issued holds every id ever
// given out and the item it leads to, so none is given out twice. ref holds
// what depends and closes name, by id: it need not exist yet, as when one of
// two projects that name each other is imported first.
//
// Version 2 adds the trash. A deletion is one item, or an epic and the tasks
// that went with it: they keep their file and position, and with them their
// place, and item.deletion says they are not there. An issued id with no item
// is that of one that was deleted for good, with its project.
//
// Version 3 keeps the order that people sort in. rank is a key of the order
// package: a file's among the epics of the project, an item's among the items
// of its file. An epic's own item has none, which puts it first in its file,
// and neither has a file of a collection. What is in the trash keeps its rank,
// and with it its place. The ranks it begins with are the order there was: the
// position of an item, which goes, and the number of an epic.
//
// Version 4 adds who a task is for. person has the accounts that have signed
// in, by what the identity provider calls them, with the name of the last time;
// one without an account is a name from an import. The number is what an item
// says, and a record never does: names change.
//
// Version 5 tells a person from the logins they have. person is somebody by a
// number of our own, with a name that is theirs to change, and active says
// whether they may use the server; one from an import may not, and has no login.
// identity is what an identity provider calls them. Version 4 did not say which
// provider that was, so such a login has none until somebody says it (Adopt).
// The keys are random. What is kept outside of the database, a session or an
// access token, has them beside the number: they are others once access ended,
// or in a database where the number is somebody else's. Nor did it know who was let in: nobody is, until somebody says so.
// Rebuilding person needs nobody to point to it meanwhile.
//
// Version 6 keeps who signed something by that number too: item.authors, as
// authorsOf writes it, for a record, which then has no name in that place, and
// deletion.person. What was signed before keeps its name until somebody says
// whose that is (Credit).
var migrations = []string{`
CREATE TABLE project (
	id       INTEGER PRIMARY KEY AUTOINCREMENT,
	key      TEXT NOT NULL UNIQUE,
	next     INTEGER NOT NULL,
	settings TEXT NOT NULL CHECK (json_valid(settings))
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
	file     INTEGER REFERENCES file (id),
	position INTEGER NOT NULL,
	key      TEXT NOT NULL UNIQUE,
	open     INTEGER NOT NULL,
	record   TEXT CHECK (record IS NULL OR json_valid(record)),
	CHECK (file IS NULL OR record IS NOT NULL)
) STRICT;
CREATE INDEX item_file ON item (file, position);
CREATE INDEX item_project ON item (project);
CREATE TABLE issued (
	key  TEXT PRIMARY KEY,
	item INTEGER NOT NULL REFERENCES item (id)
) STRICT, WITHOUT ROWID;
CREATE INDEX issued_item ON issued (item);
CREATE TABLE ref (
	item    INTEGER NOT NULL REFERENCES item (id),
	key     TEXT NOT NULL,
	depends INTEGER NOT NULL,
	PRIMARY KEY (item, key, depends)
) STRICT, WITHOUT ROWID;
CREATE INDEX ref_key ON ref (key);
CREATE TABLE archive (
	id      INTEGER PRIMARY KEY AUTOINCREMENT,
	project INTEGER NOT NULL REFERENCES project (id),
	name    TEXT NOT NULL,
	line    TEXT NOT NULL
) STRICT;
CREATE INDEX archive_project ON archive (project, id);
`, `
CREATE TABLE deletion (
	id   INTEGER PRIMARY KEY AUTOINCREMENT,
	item INTEGER NOT NULL UNIQUE REFERENCES item (id),
	at   TEXT NOT NULL,
	by   TEXT NOT NULL
) STRICT;
ALTER TABLE item ADD COLUMN deletion INTEGER REFERENCES deletion (id);
CREATE INDEX item_deletion ON item (deletion) WHERE deletion IS NOT NULL;
CREATE TABLE issued_2 (
	key  TEXT PRIMARY KEY,
	item INTEGER REFERENCES item (id)
) STRICT, WITHOUT ROWID;
INSERT INTO issued_2 (key, item) SELECT key, item FROM issued;
DROP TABLE issued;
ALTER TABLE issued_2 RENAME TO issued;
CREATE INDEX issued_item ON issued (item);
`, `
ALTER TABLE file ADD COLUMN rank TEXT NOT NULL DEFAULT '';
ALTER TABLE item ADD COLUMN rank TEXT NOT NULL DEFAULT '';
UPDATE file SET rank = printf('%09d', 500000000 + sorted.n) FROM (
	SELECT file.id, row_number() OVER (PARTITION BY file.project ORDER BY CAST(substr(item.key, instr(item.key, '-') + 1) AS INTEGER)) - 1 AS n
	FROM file JOIN item ON item.file = file.id WHERE item.record ->> '$.type' = 'epic'
) AS sorted WHERE sorted.id = file.id;
UPDATE item SET rank = printf('%09d', 500000000 + sorted.n) FROM (
	SELECT id, row_number() OVER (PARTITION BY file ORDER BY position, id) - 1 AS n
	FROM item WHERE file IS NOT NULL AND record ->> '$.type' <> 'epic'
) AS sorted WHERE sorted.id = item.id;
DROP INDEX item_file;
ALTER TABLE item DROP COLUMN position;
CREATE UNIQUE INDEX item_file ON item (file, rank);
CREATE UNIQUE INDEX file_rank ON file (project, rank) WHERE rank <> '';
`, `
CREATE TABLE person (
	id      INTEGER PRIMARY KEY AUTOINCREMENT,
	account TEXT UNIQUE CHECK (account <> ''),
	name    TEXT NOT NULL
) STRICT;
CREATE UNIQUE INDEX person_name ON person (name) WHERE account IS NULL;
ALTER TABLE item ADD COLUMN assignee INTEGER REFERENCES person (id);
`, `
CREATE TABLE identity (
	issuer  TEXT NOT NULL,
	subject TEXT NOT NULL CHECK (subject <> ''),
	person  INTEGER NOT NULL REFERENCES person (id),
	key     TEXT NOT NULL UNIQUE DEFAULT (lower(hex(randomblob(16)))),
	PRIMARY KEY (issuer, subject)
) STRICT;
CREATE TABLE person_4 AS SELECT id, account, name FROM person;
CREATE TABLE item_4 AS SELECT id, assignee FROM item WHERE assignee IS NOT NULL;
UPDATE item SET assignee = NULL WHERE assignee IS NOT NULL;
DROP TABLE person;
CREATE TABLE person (
	id     INTEGER PRIMARY KEY AUTOINCREMENT,
	name   TEXT NOT NULL CHECK (name <> ''),
	active INTEGER NOT NULL DEFAULT 0 CHECK (active IN (0, 1)),
	key    TEXT NOT NULL UNIQUE DEFAULT (lower(hex(randomblob(16))))
) STRICT;
INSERT INTO person (id, name) SELECT id, name FROM person_4 ORDER BY id;
DELETE FROM sqlite_sequence WHERE name = 'person' AND seq = 0;
INSERT INTO identity (issuer, subject, person) SELECT '', account, id FROM person_4 WHERE account IS NOT NULL;
UPDATE item SET assignee = item_4.assignee FROM item_4 WHERE item_4.id = item.id;
DROP TABLE item_4;
DROP TABLE person_4;
CREATE INDEX identity_person ON identity (person);
`, `
ALTER TABLE item ADD COLUMN authors TEXT NOT NULL DEFAULT '';
ALTER TABLE deletion ADD COLUMN person INTEGER REFERENCES person (id);
`}

// DB is an open database. What it holds is read and changed through a View,
// which knows for whom; only copying whole projects in and out, which is for
// whoever runs the server, does without.
type DB struct {
	sql *sql.DB
	// decoded holds items as they were last read, by row, because decoding
	// is most of the time a read takes.
	mu      sync.Mutex
	decoded map[int64]decoded
}

type decoded struct {
	record, authors string
	item            taskroll.Item
}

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
	d := &DB{sql: s, decoded: map[int64]decoded{}}
	if err := d.migrate(); err != nil {
		_ = s.Close()
		return nil, fmt.Errorf("%s: %w", file, err)
	}
	return d, nil
}

// Close closes the database.
func (d *DB) Close() error { return d.sql.Close() }

// current refuses to go on when a newer build has changed the database since it
// was opened: this one would leave out what it does not know.
func current(tx *sql.Tx) error {
	var have int
	if err := tx.QueryRow(`SELECT user_version FROM pragma_user_version`).Scan(&have); err != nil {
		return err
	}
	if have != len(migrations) {
		return fmt.Errorf("a newer taskroll has changed the database since (version %d, this build knows %d); start that one", have, len(migrations))
	}
	return nil
}

// write runs fn in a transaction, which holds the write lock from its start.
func (d *DB) write(fn func(tx *sql.Tx) error) error {
	return d.transact(func(tx *sql.Tx) error {
		if err := current(tx); err != nil {
			return err
		}
		return fn(tx)
	})
}

func (d *DB) transact(fn func(tx *sql.Tx) error) error {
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

// read runs fn in a transaction that only reads, so all it reads is of one
// moment.
func (d *DB) read(fn func(tx *sql.Tx) error) error {
	tx, err := d.sql.BeginTx(context.Background(), &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if err := current(tx); err != nil {
		return err
	}
	return fn(tx)
}

// Check reports whether the database answers.
func (d *DB) Check() error {
	return d.read(func(tx *sql.Tx) error {
		_, err := projects(tx)
		return err
	})
}

func (d *DB) migrate() error {
	return d.transact(func(tx *sql.Tx) error {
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

// project is a row of the table.
type project struct {
	id            int64
	key, settings string
}

func projects(tx *sql.Tx) ([]project, error) {
	rows, err := tx.Query(`SELECT id, key, settings FROM project ORDER BY key`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []project
	for rows.Next() {
		var p project
		if err := rows.Scan(&p.id, &p.key, &p.settings); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// addProject adds an empty project, and says so when the key is taken.
func addProject(tx *sql.Tx, key string, settings []byte) (project, error) {
	var n int
	if err := tx.QueryRow(`SELECT count(*) FROM project WHERE key = ?`, key).Scan(&n); err != nil {
		return project{}, err
	}
	if n > 0 {
		return project{}, fmt.Errorf("the project key %s is taken", key)
	}
	res, err := tx.Exec(`INSERT INTO project (key, next, settings) VALUES (?, 1, ?)`, key, string(settings))
	if err != nil {
		return project{}, err
	}
	id, err := res.LastInsertId()
	return project{id, key, string(settings)}, err
}

// nextID gives out the project's next number. One that is spent already, as
// the former id of an item that came back from an export, is passed over.
func nextID(tx *sql.Tx, p project) (string, error) {
	var n int64
	if err := tx.QueryRow(`SELECT next FROM project WHERE id = ?`, p.id).Scan(&n); err != nil {
		return "", err
	}
	for ; ; n++ {
		id := fmt.Sprintf("%s-%d", p.key, n)
		var spent bool
		if err := tx.QueryRow(`SELECT EXISTS (SELECT 1 FROM issued WHERE key = ?)`, id).Scan(&spent); err != nil {
			return "", err
		}
		if !spent {
			_, err := tx.Exec(`UPDATE project SET next = ? WHERE id = ?`, n+1, p.id)
			return id, err
		}
	}
}

// stored is what the database holds of a project's items, by key, for a
// write to compare with.
type stored struct {
	id, file int64
	rank     string
	open     bool
	record   string
	authors  string          // as authorsOf writes them
	assignee taskroll.Person // with its number and name only
}

// contents is one project's files, and what a write to them compares with.
type contents struct {
	files []*taskroll.File
	items map[string]stored
	names map[string]int64 // the files' rows
	epics map[int64]string // the epic of each of those
	users map[int]string   // everybody's name, by number
}

func (d *DB) load(tx *sql.Tx, p project) (*contents, error) {
	users, err := userNames(tx)
	if err != nil {
		return nil, err
	}
	rows, err := tx.Query(`SELECT file.id, file.name, item.id, item.rank, item.key, item.open, item.record, item.authors, ifnull(person.id, 0), ifnull(person.name, '')
		FROM file LEFT JOIN item ON item.file = file.id AND item.deletion IS NULL LEFT JOIN person ON person.id = item.assignee
		WHERE file.project = ? ORDER BY file.rank = '', file.rank, file.name, item.rank`, p.id)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	c := &contents{items: map[string]stored{}, names: map[string]int64{}, epics: map[int64]string{}, users: users}
	var names []string
	lines := map[string][]stored{}
	for rows.Next() {
		var file int64
		var name string
		var id sql.NullInt64
		var rank, key, record, authors sql.NullString
		var open sql.NullBool
		var who taskroll.Person
		if err := rows.Scan(&file, &name, &id, &rank, &key, &open, &record, &authors, &who.ID, &who.Name); err != nil {
			return nil, err
		}
		if _, ok := c.names[name]; !ok {
			c.names[name] = file
			names = append(names, name)
		}
		if id.Valid {
			s := stored{id.Int64, file, rank.String, open.Bool, record.String, authors.String, who}
			c.items[key.String] = s
			lines[name] = append(lines[name], s)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	gone, err := trashedEpics(tx, p)
	if err != nil {
		return nil, err
	}
	for _, name := range names {
		if gone[c.names[name]] {
			continue
		}
		f, err := d.decode(filepath.Join(taskroll.DataDir(""), name), lines[name], users)
		if err != nil {
			return nil, err
		}
		c.files = append(c.files, f)
		c.epics[c.names[name]] = f.Epic.ID
	}
	return c, nil
}

// trashedEpics finds the files whose epic is in the trash, and with it all
// they hold.
func trashedEpics(tx *sql.Tx, p project) (gone map[int64]bool, err error) {
	rows, err := tx.Query(`SELECT DISTINCT file FROM item WHERE deletion IS NOT NULL AND project = ? AND record ->> '$.type' = 'epic'`, p.id)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	gone = map[int64]bool{}
	for rows.Next() {
		var file int64
		if err := rows.Scan(&file); err != nil {
			return nil, err
		}
		gone[file] = true
	}
	return gone, rows.Err()
}

// decode makes a file of its rows. Those that have changed since they were
// last read are read, and checked, as a file's are.
func (d *DB) decode(path string, rows []stored, users map[int]string) (*taskroll.File, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	var lines bytes.Buffer
	stale := func(r stored) bool {
		have := d.decoded[r.id]
		return have.record != r.record || have.authors != r.authors
	}
	for _, r := range rows {
		if stale(r) {
			lines.WriteString(r.record + "\n")
		}
	}
	fresh, err := taskroll.Decode(path, lines.Bytes())
	if err != nil {
		return nil, err
	}
	read := fresh.Records()
	f := &taskroll.File{Path: path}
	for _, r := range rows {
		if stale(r) {
			if err := setAuthors(&read[0], r.authors); err != nil {
				return nil, err
			}
			d.decoded[r.id] = decoded{r.record, r.authors, read[0]}
			read = read[1:]
		}
		// A copy, because a write changes what it is given.
		it := d.decoded[r.id].item
		it.Assignee = r.assignee
		it.Depends, it.Closes, it.Notes = slices.Clone(it.Depends), slices.Clone(it.Closes), slices.Clone(it.Notes)
		it.Labels, it.Fields, it.Comments = slices.Clone(it.Labels), maps.Clone(it.Fields), slices.Clone(it.Comments)
		eachAuthor(&it, func(p *taskroll.Person) {
			if p.ID != 0 {
				p.Name = users[p.ID]
			}
		})
		if it.Type == taskroll.TypeEpic {
			f.Epic = it
		} else {
			f.Items = append(f.Items, it)
		}
	}
	return f, nil
}

// encode is the record of an item, without what the columns beside it say.
func encode(it taskroll.Item) (string, error) {
	it.Assignee, it.Comments = taskroll.Person{}, slices.Clone(it.Comments)
	eachAuthor(&it, func(p *taskroll.Person) {
		if p.ID != 0 {
			*p = taskroll.Person{}
		}
	})
	raw, err := taskroll.Encode(&taskroll.File{Items: []taskroll.Item{it}})
	return strings.TrimSuffix(string(raw), "\n"), err
}

// save writes a change to what have holds. Only rows that differ are written,
// and an item keeps its row wherever it moves. The order stays as it is: what
// is new in a file, and a new epic, go last.
func (d *DB) save(tx *sql.Tx, p project, c taskroll.Change, have *contents) error {
	changed, kept := map[int64]bool{}, map[string]bool{}
	for _, f := range c.Files {
		name := path.Base(filepath.ToSlash(f.Path))
		file, ok := have.names[name]
		if !ok {
			rank := ""
			if f.IsEpic() {
				var err error
				if rank, err = epicsOf(p).last(tx); err != nil {
					return err
				}
			}
			res, err := tx.Exec(`INSERT INTO file (project, name, rank) VALUES (?, ?, ?)`, p.id, name, rank)
			if err != nil {
				return err
			}
			if file, err = res.LastInsertId(); err != nil {
				return err
			}
			have.names[name] = file
		}
		changed[file] = true
		last, end := "", "" // the rank of the item before, and of a new one
		for _, it := range f.Records() {
			if err := it.Validate(); err != nil {
				return err
			}
			if taskroll.Prefix(it.ID) != p.key {
				return fmt.Errorf("%s is not an id of the project %s", it.ID, p.key)
			}
			if kept[it.ID] {
				return fmt.Errorf("%s is given twice", it.ID)
			}
			kept[it.ID] = true
			record, err := encode(it)
			if err != nil {
				return err
			}
			authors, err := authorsOf(it, have.users)
			if err != nil {
				return err
			}
			who := taskroll.Person{ID: it.Assignee.ID, Name: it.Assignee.Name}
			if who.ID == 0 && who.Name != "" {
				return fmt.Errorf("%s is assigned to %s, who is not known here", it.ID, who.Name)
			}
			was, ok := have.items[it.ID]
			now := stored{id: was.id, file: file, rank: was.rank, open: it.Open(), record: record, authors: authors, assignee: who}
			switch {
			case it.Type == taskroll.TypeEpic:
				now.rank, now.open = "", f.EpicOpen()
			case ok && was.file == file:
				if now.rank <= last {
					return fmt.Errorf("the change sorts %s, which only Reorder does; nothing was saved", it.ID)
				}
			default:
				if end == "" {
					end, err = itemsOf(file).last(tx)
				} else {
					end, err = following(end)
				}
				if err != nil {
					return err
				}
				now.rank = end
			}
			last = now.rank
			if !ok {
				if now.id, err = addItem(tx, p, it.ID, now); err != nil {
					return err
				}
			} else if was != now {
				if _, err := tx.Exec(`UPDATE item SET file = ?, rank = ?, open = ?, record = ?, authors = ?, assignee = nullif(?, 0) WHERE id = ?`, now.file, now.rank, now.open, now.record, now.authors, now.assignee.ID, now.id); err != nil {
					return err
				}
			}
			if was.record != now.record {
				if err := saveRefs(tx, now.id, it); err != nil {
					return err
				}
			}
		}
	}
	// What is gone from the files is archived, and must be in the archive: a
	// change that merely lost an item is not saved.
	archived := map[string]bool{}
	for _, line := range c.Lines {
		id, err := archivedID(line)
		if err != nil {
			return err
		}
		archived[id] = true
	}
	for key, was := range have.items {
		if changed[was.file] && !kept[key] {
			if !archived[key] && !archived[have.epics[was.file]] {
				return fmt.Errorf("the change leaves %s out without archiving or moving it; nothing was saved", key)
			}
			if _, err := tx.Exec(`UPDATE item SET file = NULL, open = 0 WHERE id = ?`, was.id); err != nil {
				return err
			}
		}
	}
	for _, line := range c.Lines {
		if _, err := tx.Exec(`INSERT INTO archive (project, name, line) VALUES (?, ?, ?)`, p.id, c.Archive, line); err != nil {
			return err
		}
	}
	return nil
}

// addItem adds an item and spends its id. One with no file is archived.
func addItem(tx *sql.Tx, p project, id string, s stored) (int64, error) {
	file, record := sql.NullInt64{Int64: s.file, Valid: s.file != 0}, sql.NullString{String: s.record, Valid: s.record != ""}
	res, err := tx.Exec(`INSERT INTO item (project, file, rank, key, open, record, authors, assignee) VALUES (?, ?, ?, ?, ?, ?, ?, nullif(?, 0))`, p.id, file, s.rank, id, s.open, record, s.authors, s.assignee.ID)
	if err != nil {
		return 0, err
	}
	row, err := res.LastInsertId()
	if err != nil {
		return 0, err
	}
	return row, issue(tx, id, row)
}

// issue spends an id on an item, for good.
func issue(tx *sql.Tx, id string, item int64) error {
	_, err := tx.Exec(`INSERT INTO issued (key, item) VALUES (?, ?)`, id, item)
	return err
}

func saveRefs(tx *sql.Tx, item int64, it taskroll.Item) error {
	if _, err := tx.Exec(`DELETE FROM ref WHERE item = ?`, item); err != nil {
		return err
	}
	for i, refs := range [][]string{it.Closes, it.Depends} {
		for _, r := range refs {
			if id, ok := taskroll.KeyedRef(r); ok {
				if _, err := tx.Exec(`INSERT OR IGNORE INTO ref (item, key, depends) VALUES (?, ?, ?)`, item, id, i); err != nil {
					return err
				}
			}
		}
	}
	return nil
}
