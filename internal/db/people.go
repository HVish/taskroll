package db

import (
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/hvish/taskroll"
)

// Identity is a login: what an identity provider calls somebody. Two providers
// can have the same subject for different people.
type Identity struct{ Issuer, Subject string }

// User is somebody who can use the server, or could. The number is the server's
// own and never changes; the name and the logins can.
type User struct {
	ID         int
	Name       string
	Active     bool
	Identities []Identity
	// Key is what an access token has to match. It changes when the user is
	// stopped.
	Key string
	// Session is the same for a session, of the login that was asked about. It
	// changes when that is unlinked, too.
	Session string
}

// ErrNameTaken is a name that another user has.
var ErrNameTaken = errors.New("somebody else here goes by that name: add something that tells you apart")

// ErrNoUser is a login that belongs to nobody here.
var ErrNoUser = errors.New("no such user")

// person is a row of the table, and whether a login leads to it. A name that
// came with an import has none, and is not active.
type person struct {
	id            int
	name          string
	active, known bool
}

func people(tx *sql.Tx) ([]person, error) {
	rows, err := tx.Query(`SELECT id, name, active, EXISTS (SELECT 1 FROM identity WHERE identity.person = person.id) FROM person ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []person
	for rows.Next() {
		var p person
		if err := rows.Scan(&p.id, &p.name, &p.active, &p.known); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func userOf(tx *sql.Tx, id int) (User, error) {
	u := User{ID: id}
	err := tx.QueryRow(`SELECT name, active, key FROM person WHERE id = ?`, id).Scan(&u.Name, &u.Active, &u.Key)
	if errors.Is(err, sql.ErrNoRows) {
		return User{}, fmt.Errorf("%w: %d", ErrNoUser, id)
	}
	if err != nil {
		return User{}, err
	}
	rows, err := tx.Query(`SELECT issuer, subject FROM identity WHERE person = ? ORDER BY issuer, subject`, id)
	if err != nil {
		return User{}, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var i Identity
		if err := rows.Scan(&i.Issuer, &i.Subject); err != nil {
			return User{}, err
		}
		u.Identities = append(u.Identities, i)
	}
	return u, rows.Err()
}

// owner is the number of the one a login belongs to, or ErrNoUser.
func owner(tx *sql.Tx, i Identity) (id int, err error) {
	err = tx.QueryRow(`SELECT person FROM identity WHERE issuer = ? AND subject = ?`, i.Issuer, i.Subject).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, ErrNoUser
	}
	return id, err
}

// User is the one with a number, or ErrNoUser.
func (d *DB) User(id int) (u User, err error) {
	err = d.read(func(tx *sql.Tx) error { u, err = userOf(tx, id); return err })
	return u, err
}

// Users are all of them, those from an import too, by number.
func (d *DB) Users() (out []User, err error) {
	err = d.read(func(tx *sql.Tx) error {
		all, err := people(tx)
		if err != nil {
			return err
		}
		for _, p := range all {
			u, err := userOf(tx, p.id)
			if err != nil {
				return err
			}
			out = append(out, u)
		}
		return nil
	})
	return out, err
}

func ownerOf(tx *sql.Tx, i Identity) (User, error) {
	id, err := owner(tx, i)
	if err != nil {
		return User{}, err
	}
	u, err := userOf(tx, id)
	if err != nil {
		return User{}, err
	}
	var login string
	err = tx.QueryRow(`SELECT key FROM identity WHERE issuer = ? AND subject = ?`, i.Issuer, i.Subject).Scan(&login)
	u.Session = login + u.Key
	return u, err
}

// Owner is whose login i is, or ErrNoUser. They need not be active.
func (d *DB) Owner(i Identity) (u User, err error) {
	err = d.read(func(tx *sql.Tx) error { u, err = ownerOf(tx, i); return err })
	return u, err
}

// SignedIn is Owner for somebody who signs in, with the name the provider has
// for them. That is taken only by one who has no name here yet: from then on it
// is their own to change, and the provider's does not touch it.
func (d *DB) SignedIn(i Identity, name string) (u User, err error) {
	nameless := func() bool { return u.Active && name != "" && taskroll.Unnamed(u.Name) }
	if u, err = d.Owner(i); err != nil || !nameless() {
		return u, err // a stranger never gets to write
	}
	err = d.write(func(tx *sql.Tx) error {
		if u, err = ownerOf(tx, i); err != nil || !nameless() {
			return err
		}
		if err := rename(tx, u.ID, name); err != nil {
			return err
		}
		u, err = ownerOf(tx, i)
		return err
	})
	return u, err
}

func rename(tx *sql.Tx, id int, name string) error {
	name = taskroll.PersonName(name)
	if err := taskroll.CheckPersonName(name); err != nil {
		return err
	}
	if taskroll.Unnamed(name) {
		return fmt.Errorf("%q is what the server calls somebody without a name", name)
	}
	_, err := tx.Exec(`UPDATE person SET name = ? WHERE id = ?`, name, id)
	return err
}

// change runs fn on somebody who exists, and returns them as they are then.
func (d *DB) change(id int, fn func(tx *sql.Tx, u User) error) (u User, err error) {
	err = d.write(func(tx *sql.Tx) error {
		if u, err = userOf(tx, id); err != nil {
			return err
		}
		if err := fn(tx, u); err != nil {
			return err
		}
		u, err = userOf(tx, id)
		return err
	})
	return u, err
}

// Rename gives somebody another name.
func (d *DB) Rename(id int, name string) (User, error) {
	return d.change(id, func(tx *sql.Tx, _ User) error { return rename(tx, id, name) })
}

// TakeName is Rename by the user itself, who cannot take the name of another.
func (d *DB) TakeName(id int, name string) (User, error) {
	return d.change(id, func(tx *sql.Tx, _ User) error {
		all, err := people(tx)
		if err != nil {
			return err
		}
		for _, p := range all {
			if p.id != id && (p.active || p.known) && strings.EqualFold(taskroll.PersonName(p.name), taskroll.PersonName(name)) {
				return ErrNameTaken
			}
		}
		return rename(tx, id, name)
	})
}

// SetActive lets somebody use the server, or stops them. The sessions and
// access tokens of one who was stopped do not come back.
func (d *DB) SetActive(id int, active bool) (User, error) {
	return d.change(id, func(tx *sql.Tx, u User) error {
		if active && len(u.Identities) == 0 {
			return fmt.Errorf("%s has no login; link one first", u.Name)
		}
		_, err := tx.Exec(`UPDATE person SET active = ?1, key = iif(?1, key, lower(hex(randomblob(16)))) WHERE id = ?2`, active, id)
		return err
	})
}

// AddUser makes a user who signs in as i. Without a name they are called by
// their number until the provider says one.
func (d *DB) AddUser(i Identity, name string) (u User, err error) {
	err = d.write(func(tx *sql.Tx) error {
		if err := free(tx, i); err != nil {
			return err
		}
		res, err := tx.Exec(`INSERT INTO person (name, active) VALUES ('new', 1)`)
		if err != nil {
			return err
		}
		id, err := res.LastInsertId()
		if err != nil {
			return err
		}
		if name != "" {
			err = rename(tx, int(id), name)
		} else {
			_, err = tx.Exec(`UPDATE person SET name = ? WHERE id = ?`, fmt.Sprintf("account %d", id), id)
		}
		if err != nil {
			return err
		}
		if err := addIdentity(tx, i, int(id)); err != nil {
			return err
		}
		u, err = userOf(tx, int(id))
		return err
	})
	return u, err
}

// Link lets somebody sign in as i too.
func (d *DB) Link(id int, i Identity) (User, error) {
	return d.change(id, func(tx *sql.Tx, _ User) error {
		if err := free(tx, i); err != nil {
			return err
		}
		return addIdentity(tx, i, id)
	})
}

// Unlink ends a login, and returns whose it was.
func (d *DB) Unlink(i Identity) (u User, err error) {
	err = d.write(func(tx *sql.Tx) error {
		if err := adopted(tx); err != nil {
			return err
		}
		id, err := owner(tx, i)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(`DELETE FROM identity WHERE issuer = ? AND subject = ?`, i.Issuer, i.Subject); err != nil {
			return err
		}
		u, err = userOf(tx, id)
		return err
	})
	return u, err
}

func addIdentity(tx *sql.Tx, i Identity, id int) error {
	if i.Issuer == "" || i.Subject == "" {
		return errors.New("a login is a provider and an id there")
	}
	_, err := tx.Exec(`INSERT INTO identity (issuer, subject, person) VALUES (?, ?, ?)`, i.Issuer, i.Subject, id)
	return err
}

// free says whose a login is already, if somebody's.
func free(tx *sql.Tx, i Identity) error {
	if err := adopted(tx); err != nil {
		return err
	}
	id, err := owner(tx, i)
	if errors.Is(err, ErrNoUser) {
		return nil
	}
	if err != nil {
		return err
	}
	u, err := userOf(tx, id)
	if err != nil {
		return err
	}
	return fmt.Errorf("this login is that of user %d, %s", u.ID, u.Name)
}

// adopted refuses to go on while some logins have no provider.
func adopted(tx *sql.Tx) error {
	var n int
	if err := tx.QueryRow(`SELECT count(*) FROM identity WHERE issuer = ''`).Scan(&n); err != nil || n == 0 {
		return err
	}
	return errors.New("an earlier release did not write down which provider its logins are of: say it with: taskroll server user adopt --issuer URL")
}

// Adopted returns an error while there are logins of which nobody has said the
// provider.
func (d *DB) Adopted() error { return d.read(adopted) }

// Adopt says of which provider the logins are that an earlier release kept
// without it, and returns how many. That is the one the server had then.
func (d *DB) Adopt(issuer string) (n int64, err error) {
	if issuer == "" {
		return 0, errors.New("no provider")
	}
	err = d.write(func(tx *sql.Tx) error {
		res, err := tx.Exec(`UPDATE identity SET issuer = ? WHERE issuer = ''`, issuer)
		if err != nil {
			return err
		}
		n, err = res.RowsAffected()
		return err
	})
	return n, err
}

// People are those who can be assigned a task of the project key, or with no
// key, or ALL, of any that the user may see: whoever is active and may
// use it. me is the number of the user itself, 0 when it is nobody.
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
		if p.id == v.user && p.active {
			return p.id
		}
	}
	return 0
}

// allows says whether somebody may use a project.
func (v *View) allows(p person, key string) bool { return p.active && v.can(p.id, key) }

// choosable is everybody of all who may use one of the projects, by name.
func (v *View) choosable(all []person, in []project) []taskroll.Person {
	out := []taskroll.Person{}
	for _, p := range all {
		if slices.ContainsFunc(in, func(at project) bool { return v.allows(p, at.key) }) {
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
				who := taskroll.Person{ID: p.id, Name: p.name, Gone: !s.v.allows(p, key)}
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
	Known bool // it is that of one user here, which now has them
}

// link finds a user for each name that tasks are assigned to. That is the
// only one with exactly this name, of those that may use the project. When there
// is none, or several, or the name was made up by a server, it is kept as
// somebody without a login, so no one gets the tasks of another. Whoever signed
// something is found the same way, or else stays the name it has.
func link(tx *sql.Tx, files []*taskroll.File, may func(user int) bool) ([]ImportedPerson, []Signed, error) {
	all, err := people(tx)
	if err != nil {
		return nil, nil, err
	}
	called := func(name string) (out []int) { // the users
		for _, p := range all {
			if p.name == name && p.active && may(p.id) && !taskroll.Unnamed(name) {
				out = append(out, p.id)
			}
		}
		return out
	}
	signed := map[string]int{}
	ids, count := map[string]int{}, map[string]*ImportedPerson{}
	var out []*ImportedPerson
	each(files, func(it *taskroll.Item) {
		eachAuthor(it, func(p *taskroll.Person) {
			if of := called(p.Name); len(of) == 1 {
				p.ID = of[0]
				signed[p.Name]++
			}
		})
		name := it.Assignee.Name
		if name == "" || err != nil {
			return
		}
		if count[name] == nil {
			var without []int
			ofUsers := called(name)
			for _, p := range all {
				if p.name == name && !p.known && !p.active {
					without = append(without, p.id)
				}
			}
			switch {
			case len(ofUsers) == 1:
				ids[name] = ofUsers[0]
			case len(without) > 0:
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
			count[name] = &ImportedPerson{Name: name, Known: len(ofUsers) == 1}
			out = append(out, count[name])
		}
		count[name].Tasks++
		it.Assignee.ID = ids[name]
	})
	list := make([]ImportedPerson, len(out))
	for i, p := range out {
		list[i] = *p
	}
	return list, bySize(signed), err
}
