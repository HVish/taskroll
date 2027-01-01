package db

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	"github.com/hvish/taskroll"
)

// authors says which users signed an item, by number. What a user signed has
// no name in the record, which is filled in as it is read; 0 is for the names
// that the record has itself, those of nobody here.
type authors struct {
	Created  int   `json:"created,omitempty"`
	Closed   int   `json:"closed,omitempty"`
	Comments []int `json:"comments,omitempty"` // in the order of the comments, up to the last by a user
}

// eachAuthor runs fn on whoever signed something of an item.
func eachAuthor(it *taskroll.Item, fn func(p *taskroll.Person)) {
	fn(&it.CreatedBy)
	fn(&it.ClosedBy)
	for i := range it.Comments {
		fn(&it.Comments[i].Author)
	}
}

// authorsOf is what the column authors has for an item. Everybody has to be
// one of users, unless that is nil.
func authorsOf(it taskroll.Item, users map[int]string) (string, error) {
	a := authors{Created: it.CreatedBy.ID, Closed: it.ClosedBy.ID}
	for i, c := range it.Comments {
		if c.Author.ID != 0 {
			a.Comments = append(append(a.Comments, make([]int, i-len(a.Comments))...), c.Author.ID)
		}
	}
	for _, id := range append([]int{a.Created, a.Closed}, a.Comments...) {
		if _, ok := users[id]; !ok && id != 0 && users != nil {
			return "", fmt.Errorf("%s is signed by user %d, who is not known here", it.ID, id)
		}
	}
	if a.Created == 0 && a.Closed == 0 && a.Comments == nil {
		return "", nil
	}
	raw, err := json.Marshal(a)
	return string(raw), err
}

// setAuthors puts the numbers into an item as its record has it.
func setAuthors(it *taskroll.Item, column string) error {
	if column == "" {
		return nil
	}
	var a authors
	if err := json.Unmarshal([]byte(column), &a); err != nil {
		return fmt.Errorf("%s: who signed it: %w", it.ID, err)
	}
	if len(a.Comments) > len(it.Comments) {
		return fmt.Errorf("%s has fewer comments than were signed", it.ID)
	}
	it.CreatedBy.ID, it.ClosedBy.ID = a.Created, a.Closed
	for i, id := range a.Comments {
		it.Comments[i].Author.ID = id
	}
	return nil
}

func userNames(tx *sql.Tx) (map[int]string, error) {
	all, err := people(tx)
	names := make(map[int]string, len(all))
	for _, p := range all {
		names[p.id] = p.name
	}
	return names, err
}

// Signed is a name, and how much is signed with it.
type Signed struct {
	Name  string
	Times int
}

// Unknown lists the names of nobody here, the most used first. They are from an
// import, or from before a server kept who signed what.
func (d *DB) Unknown() ([]Signed, error) {
	count := map[string]int{}
	err := d.read(func(tx *sql.Tx) error {
		all, err := signedRows(tx)
		if err != nil {
			return err
		}
		for _, r := range all {
			eachAuthor(&r.item, func(p *taskroll.Person) {
				if p.ID == 0 && p.Name != "" {
					count[p.Name]++
				}
			})
		}
		rows, err := tx.Query(`SELECT by FROM deletion WHERE person IS NULL`)
		if err != nil {
			return err
		}
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			var by string
			if err := rows.Scan(&by); err != nil {
				return err
			}
			count[by]++
		}
		return rows.Err()
	})
	return bySize(count), err
}

func bySize(count map[string]int) (out []Signed) {
	for name, n := range count {
		out = append(out, Signed{name, n})
	}
	slices.SortFunc(out, func(a, b Signed) int {
		if a.Times != b.Times {
			return b.Times - a.Times
		}
		if a.Name < b.Name {
			return -1
		}
		return 1
	})
	return out
}

// Credit makes everything that is signed with one of names, and is no user's,
// that of a user, and says how much that was. Every name has to be in use.
func (d *DB) Credit(id int, names []string) (u User, times int, err error) {
	u, err = d.change(id, func(tx *sql.Tx, _ User) error {
		if len(names) == 0 {
			return errors.New("name what is theirs")
		}
		all, err := signedRows(tx)
		if err != nil {
			return err
		}
		used := map[string]int{}
		for _, r := range all {
			theirs := false
			eachAuthor(&r.item, func(p *taskroll.Person) {
				if p.ID == 0 && slices.Contains(names, p.Name) {
					used[p.Name]++
					p.ID, theirs = id, true
				}
			})
			if !theirs {
				continue
			}
			by, err := authorsOf(r.item, nil)
			if err != nil {
				return err
			}
			record, err := encode(r.item)
			if err != nil {
				return err
			}
			if _, err := tx.Exec(`UPDATE item SET record = ?, authors = ? WHERE id = ?`, record, by, r.id); err != nil {
				return err
			}
		}
		for _, name := range slices.Compact(slices.Sorted(slices.Values(names))) {
			res, err := tx.Exec(`UPDATE deletion SET person = ?, by = '' WHERE person IS NULL AND by = ?`, id, name)
			if err != nil {
				return err
			}
			n, err := res.RowsAffected()
			if err != nil {
				return err
			}
			if used[name] += int(n); name == "" || used[name] == 0 {
				return fmt.Errorf("nothing is signed %q, or it is a user's already", name)
			}
			times += used[name]
		}
		return nil
	})
	return u, times, err
}

type signedRow struct {
	id   int64
	item taskroll.Item
}

// signedRows reads every item there is, in the trash and archived ones as well.
func signedRows(tx *sql.Tx) (out []signedRow, err error) {
	rows, err := tx.Query(`SELECT id, record, authors FROM item WHERE record IS NOT NULL ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var id int64
		var record, by string
		if err := rows.Scan(&id, &record, &by); err != nil {
			return nil, err
		}
		f, err := taskroll.Decode("record", []byte(record))
		if err != nil {
			return nil, err
		}
		it := f.Records()[0]
		if err := setAuthors(&it, by); err != nil {
			return nil, err
		}
		out = append(out, signedRow{id, it})
	}
	return out, rows.Err()
}
