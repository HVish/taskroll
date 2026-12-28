package db

import (
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/hvish/taskroll"
)

// person is a row of the table: an account that has signed in, or a name that
// came with an import and belongs to no account here.
type person struct {
	id      int
	account string // the identity provider's id for it, which goes no further than here
	name    string
}

func people(tx *sql.Tx) ([]person, error) {
	rows, err := tx.Query(`SELECT id, ifnull(account, ''), name FROM person ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []person
	for rows.Next() {
		var p person
		if err := rows.Scan(&p.id, &p.account, &p.name); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// Name is what an account goes by, "" for one that has not signed in.
func (d *DB) Name(account string) (name string, err error) {
	err = d.read(func(tx *sql.Tx) error {
		err := tx.QueryRow(`SELECT name FROM person WHERE account = ?`, account).Scan(&name)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		return err
	})
	return name, err
}

// SignedIn keeps the name of an account that has signed in, which can be
// assigned tasks from then on, and returns the name it goes by. One without a
// name to show is called by its number here.
func (d *DB) SignedIn(account, name string) (string, error) {
	err := d.write(func(tx *sql.Tx) error {
		all, err := people(tx)
		if err != nil {
			return err
		}
		i := slices.IndexFunc(all, func(p person) bool { return p.account == account })
		if i >= 0 && (name == "" || name == all[i].name) {
			name = all[i].name
			return nil
		}
		if i >= 0 {
			_, err := tx.Exec(`UPDATE person SET name = ? WHERE id = ?`, name, all[i].id)
			return err
		}
		res, err := tx.Exec(`INSERT INTO person (account, name) VALUES (?, ?)`, account, name)
		if err != nil || name != "" {
			return err
		}
		id, err := res.LastInsertId()
		if err != nil {
			return err
		}
		name = fmt.Sprintf("account %d", id)
		_, err = tx.Exec(`UPDATE person SET name = ? WHERE id = ?`, name, id)
		return err
	})
	return name, err
}

// Unknown returns those of the accounts that have not signed in, as far as the
// database knows.
func (d *DB) Unknown(accounts []string) (out []string, err error) {
	err = d.read(func(tx *sql.Tx) error {
		all, err := people(tx)
		if err != nil {
			return err
		}
		for _, a := range accounts {
			if !slices.ContainsFunc(all, func(p person) bool { return p.account == a }) {
				out = append(out, a)
			}
		}
		return nil
	})
	return out, err
}

// People are those who can be assigned a task of the project key, or with no
// key, or ALL, of any that the account may see: whoever has signed in and may
// use it. me is the number of the account itself, 0 when it has not signed in.
func (v *View) People(key string) (out []taskroll.Person, me int, err error) {
	err = v.read(func(s *scope) error {
		from := s.seen
		if key != "" && taskroll.ProjectKey(key) != taskroll.AllProjects {
			p, err := s.project(key)
			if err != nil {
				return err
			}
			from = []project{p}
		}
		all, err := people(s.tx)
		out, me = v.choosable(all, from), v.me(all)
		return err
	})
	return out, me, err
}

func (v *View) me(all []person) int {
	for _, p := range all {
		if p.account == v.account && p.account != "" {
			return p.id
		}
	}
	return 0
}

// choosable is everybody of all who may use one of the projects, by name.
func (v *View) choosable(all []person, in []project) []taskroll.Person {
	out := []taskroll.Person{}
	for _, p := range all {
		if p.account != "" && slices.ContainsFunc(in, func(at project) bool { return v.can(p.account, at.key) }) {
			out = append(out, taskroll.Person{ID: p.id, Name: p.name})
		}
	}
	for i := range out {
		out[i].Shared = slices.ContainsFunc(out, func(p taskroll.Person) bool { return p.ID != out[i].ID && strings.EqualFold(p.Name, out[i].Name) })
	}
	slices.SortStableFunc(out, func(a, b taskroll.Person) int {
		return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
	})
	return out
}

// introduce completes the people that tasks are assigned to: whether they can
// still use the project, and whether their name alone tells who they are.
func (s *scope) introduce(files []*taskroll.File) error {
	all, err := people(s.tx)
	if err != nil {
		return err
	}
	named := map[int]taskroll.Person{}
	for _, p := range s.v.choosable(all, s.seen) {
		named[p.ID] = p
	}
	known := map[string]map[int]taskroll.Person{} // by project
	each(files, func(it *taskroll.Item) {
		if it.Assignee.ID == 0 {
			return
		}
		key := taskroll.Prefix(it.ID)
		if known[key] == nil {
			known[key] = map[int]taskroll.Person{}
			for _, p := range all {
				who := taskroll.Person{ID: p.id, Name: p.name, Gone: p.account == "" || !s.v.can(p.account, key)}
				if !who.Gone {
					who.Shared = named[p.id].Shared
				}
				known[key][p.id] = who
			}
		}
		it.Assignee = known[key][it.Assignee.ID]
	})
	return nil
}

// pick finds who is to have a task of the project, in the transaction that
// saves it.
func (s *scope) pick(choice string, in project) (taskroll.Person, error) {
	all, err := people(s.tx)
	if err != nil {
		return taskroll.Person{}, err
	}
	return taskroll.PickPerson(choice, s.v.choosable(all, []project{in}), s.v.me(all))
}

// ImportedPerson is a name that tasks of an import are assigned to.
type ImportedPerson struct {
	Name  string
	Tasks int
	Known bool // it is that of one account here, which now has them
}

// link finds an account for each name that tasks are assigned to. That is the
// only one with exactly this name, of those that may use the project. When there
// is none, or several, or the name was made up by a server, it is kept as
// somebody without an account, so no one gets the tasks of another.
func link(tx *sql.Tx, files []*taskroll.File, may func(account string) bool) ([]ImportedPerson, error) {
	all, err := people(tx)
	if err != nil {
		return nil, err
	}
	ids, count := map[string]int{}, map[string]*ImportedPerson{}
	var out []*ImportedPerson
	each(files, func(it *taskroll.Item) {
		name := it.Assignee.Name
		if name == "" || err != nil {
			return
		}
		if count[name] == nil {
			var ofAccounts, without []int
			for _, p := range all {
				switch {
				case p.name != name:
				case p.account == "":
					without = append(without, p.id)
				case may(p.account) && !taskroll.Unnamed(name):
					ofAccounts = append(ofAccounts, p.id)
				}
			}
			switch {
			case len(ofAccounts) == 1:
				ids[name] = ofAccounts[0]
			case len(without) == 1:
				ids[name] = without[0]
			default:
				var res sql.Result
				var id int64
				if res, err = tx.Exec(`INSERT INTO person (name) VALUES (?)`, name); err != nil {
					return
				}
				if id, err = res.LastInsertId(); err != nil {
					return
				}
				ids[name] = int(id)
			}
			count[name] = &ImportedPerson{Name: name, Known: len(ofAccounts) == 1}
			out = append(out, count[name])
		}
		count[name].Tasks++
		it.Assignee.ID = ids[name]
	})
	list := make([]ImportedPerson, len(out))
	for i, p := range out {
		list[i] = *p
	}
	return list, err
}
