package db

import (
	"database/sql"
	"errors"
	"fmt"

	"github.com/hvish/taskroll"
	"github.com/hvish/taskroll/internal/order"
)

// lane is the rows that are sorted among one another: the files of a
// project's epics, or the items of a file. What is in the trash is one of
// them, so nothing is given the rank it comes back to.
type lane struct {
	table, column string
	of            int64
}

func epicsOf(p project) lane  { return lane{"file", "project", p.id} }
func itemsOf(file int64) lane { return lane{"item", "file", file} }
func (l lane) in(q string) string {
	return fmt.Sprintf(q, l.table, l.column+` = ? AND rank <> ''`)
}

// one reads the rank a query finds, or none.
func one(tx *sql.Tx, query string, args ...any) (rank string, err error) {
	err = tx.QueryRow(query, args...).Scan(&rank)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return rank, err
}

// last is the rank past every other.
func (l lane) last(tx *sql.Tx) (string, error) {
	end, err := one(tx, l.in(`SELECT rank FROM %s WHERE %s ORDER BY rank DESC LIMIT 1`), l.of)
	if err != nil {
		return "", err
	}
	return following(end)
}

// following is the rank after the last one.
func following(end string) (string, error) {
	rank, ok := order.Between(end, "")
	if !ok {
		return "", fmt.Errorf("there is no place after the rank %s", end)
	}
	return rank, nil
}

// between finds the ranks of the two that row is to go between, itself left
// out. Beside one neighbour is next to it, whatever the trash has there.
func (l lane) between(tx *sql.Tx, row int64, to taskroll.Place, after, before int64) (a, b string, err error) {
	rank := func(of int64) (string, error) {
		return one(tx, l.in(`SELECT rank FROM %s WHERE %s AND id = ?`), l.of, of)
	}
	if after != 0 {
		if a, err = rank(after); err != nil {
			return "", "", err
		}
	}
	if before != 0 {
		if b, err = rank(before); err != nil {
			return "", "", err
		}
		if a > b {
			return "", "", taskroll.ErrSwapped
		}
	}
	switch {
	case before != 0:
		a, err = one(tx, l.in(`SELECT rank FROM %s WHERE %s AND id <> ? AND rank < ? ORDER BY rank DESC LIMIT 1`), l.of, row, b)
	case after != 0 || to.First: // the first is after no rank
		b, err = one(tx, l.in(`SELECT rank FROM %s WHERE %s AND id <> ? AND rank > ? ORDER BY rank LIMIT 1`), l.of, row, a)
	default:
		a, err = one(tx, l.in(`SELECT rank FROM %s WHERE %s AND id <> ? ORDER BY rank DESC LIMIT 1`), l.of, row)
	}
	return a, b, err
}

// move changes the rank of one row, unless it is in its place already.
func (l lane) move(tx *sql.Tx, row int64, to taskroll.Place, after, before int64) error {
	for tried := false; ; tried = true {
		a, b, err := l.between(tx, row, to, after, before)
		if err != nil {
			return err
		}
		have, err := one(tx, l.in(`SELECT rank FROM %s WHERE %s AND id = ?`), l.of, row)
		if err != nil || have > a && (b == "" || have < b) {
			return err
		}
		if rank, ok := order.Between(a, b); ok {
			_, err := tx.Exec(fmt.Sprintf(`UPDATE %s SET rank = ? WHERE id = ?`, l.table), rank, row)
			return err
		}
		if tried {
			return fmt.Errorf("there is no place between the ranks %q and %q", a, b)
		}
		if err := l.spread(tx); err != nil {
			return err
		}
	}
}

// spread gives every row a new rank, in the order there is, when there is no
// room left between two.
func (l lane) spread(tx *sql.Tx) error {
	rows, err := tx.Query(l.in(`SELECT id FROM %s WHERE %s ORDER BY rank`), l.of)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return err
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	// Out of the way first: no two have one rank, at any moment.
	if _, err := tx.Exec(fmt.Sprintf(`UPDATE %s SET rank = '-' || rank WHERE %s = ? AND rank <> ''`, l.table, l.column), l.of); err != nil {
		return err
	}
	set, err := tx.Prepare(fmt.Sprintf(`UPDATE %s SET rank = ? WHERE id = ?`, l.table))
	if err != nil {
		return err
	}
	defer func() { _ = set.Close() }()
	for i, id := range ids {
		if _, err := set.Exec(order.Nth(i), id); err != nil {
			return err
		}
	}
	return nil
}

// Reorder puts an item in another place in the order, in one transaction with
// finding its neighbours, which are named by id. Its rank alone changes.
func (r *records) Reorder(id string, to taskroll.Place) error {
	return r.v.write(func(s *scope) error {
		if err := r.same(s); err != nil {
			return err
		}
		it, err := s.sorted(id)
		if err != nil {
			return err
		}
		if it.epic == "" {
			return taskroll.NotSorted(it.key)
		}
		epic := it.epic
		if it.isEpic() {
			epic = ""
		}
		var beside [2]int64
		for i, n := range []string{to.After, to.Before} {
			if n == "" {
				continue
			}
			there, err := s.sorted(n)
			switch {
			case err != nil:
				return err
			case there.id == it.id:
				return fmt.Errorf("%s cannot go beside itself", it.key)
			case there.isEpic() != it.isEpic(), it.isEpic() && there.project.id != it.project.id, !it.isEpic() && there.file != it.file:
				return taskroll.NotBeside(it.key, there.key, epic)
			}
			beside[i] = there.row()
		}
		l := itemsOf(it.file)
		if it.isEpic() {
			l = epicsOf(it.project)
		}
		return l.move(s.tx, it.row(), to, beside[0], beside[1])
	})
}

// sortable is a live item and the epic it is in, or is.
type sortable struct {
	found
	epic string
}

func (i sortable) isEpic() bool { return i.key == i.epic }

// row is the row that has the rank.
func (i sortable) row() int64 {
	if i.isEpic() {
		return i.file
	}
	return i.id
}

func (s *scope) sorted(id string) (sortable, error) {
	f, err := s.live(id)
	if err != nil {
		return sortable{}, err
	}
	var epic string
	var archived bool
	err = s.tx.QueryRow(`SELECT key, record ->> '$.archived' IS NOT NULL FROM item WHERE file = ? AND rank = ''`, f.file).Scan(&epic, &archived)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return sortable{}, err
	}
	if archived {
		return sortable{}, &taskroll.ArchivedError{ID: f.key}
	}
	return sortable{f, epic}, nil
}
