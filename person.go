package taskroll

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

// Person is somebody a task can be assigned to, or who signed something: a
// user of a server. In files, where there are no accounts, it is a name.
//
// The server tells people apart by its own number for the user, which stays
// when the name changes. What an identity provider calls them is
// known to the server alone.
type Person struct {
	Name string
	ID   int // 0 for a name in a file
	// Shared is set when another who can be assigned has the same name.
	Shared bool
	// Gone is set for one who cannot use the project (any more). The tasks
	// they have stay theirs, and they get no more.
	Gone bool
}

// Label is how a person is told from the others: by name, and by number too
// where two have one name. It is also a way to choose them.
func (p Person) Label() string {
	if p.Shared {
		return p.numbered()
	}
	return p.Name
}

func (p Person) numbered() string { return p.Name + p.Handle() }

// Handle is what the board names a person by, #3, and "" for nobody.
func (p Person) Handle() string {
	if p.ID == 0 {
		return ""
	}
	return "#" + strconv.Itoa(p.ID)
}

// MarshalJSON writes a person into a record by name. It escapes no HTML, as a
// record has none escaped; an encoder that is to escape it does so afterwards.
func (p Person) MarshalJSON() ([]byte, error) {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	err := enc.Encode(p.Name)
	return b.Bytes(), err
}

// UnmarshalJSON reads the name a record has.
func (p *Person) UnmarshalJSON(raw []byte) error {
	*p = Person{}
	return json.Unmarshal(raw, &p.Name)
}

// ErrNoAccounts is why a task in a repository cannot be assigned.
var ErrNoAccounts = errors.New("a repository's tracker has no accounts to assign a task to; that takes a server")

const maxPersonName = 100

var address = regexp.MustCompile(`\S@\S`)

// Visible says whether r may be in a person's name: one that does not show would
// make two names look like one.
func Visible(r rune) bool {
	return unicode.IsGraphic(r) && !unicode.In(r, unicode.Other_Default_Ignorable_Code_Point, unicode.Variation_Selector) && r != '\u2800'
}

// choice matches what PickPerson reads as something else than a name.
var choice = regexp.MustCompile(`(?i)^(me|none)$|#[0-9]`)

// PersonName is a name as it is kept, from one that somebody typed or a provider
// sent: one space between words, and one way to write each character, so that
// names which look the same are the same.
func PersonName(typed string) string {
	return strings.Join(strings.Fields(norm.NFKC.String(typed)), " ")
}

// CheckPersonName says whether name can be shown for a person. An e-mail
// address cannot: a tracker neither keeps nor shows them. Nor can what is a way
// to choose somebody else, such as robin#3.
func CheckPersonName(name string) error {
	switch {
	case name == "" || strings.TrimSpace(name) != name:
		return fmt.Errorf("%q is not a name", name)
	case len(name) > maxPersonName:
		return fmt.Errorf("a name has at most %d bytes", maxPersonName)
	case strings.ContainsFunc(name, func(r rune) bool { return !Visible(r) }):
		return fmt.Errorf("the name %q has characters that do not show", name)
	case address.MatchString(name):
		return errors.New("a person goes by a name here, not by an e-mail address")
	case choice.MatchString(name):
		return fmt.Errorf("the name %q would stand for somebody else where a person is chosen", name)
	}
	return nil
}

// Unnamed says whether name is what a server calls an account that has no name
// to show: account and its number. On another server that is somebody else.
func Unnamed(name string) bool { return unnamed.MatchString(name) }

var unnamed = regexp.MustCompile(`(?i)^account [0-9]+$`)

// PickPerson finds whom somebody means: a name, in any case; the name with the
// number, robin#3, where two share it; the number alone, #3; "me", who is the
// one numbered me; or "none", also "", for nobody.
func PickPerson(asked string, from []Person, me int) (Person, error) {
	asked = strings.TrimSpace(asked)
	is := func(match func(p Person) bool) (found []Person) {
		for _, p := range from {
			if match(p) {
				found = append(found, p)
			}
		}
		return found
	}
	var found []Person
	switch lower := strings.ToLower(asked); {
	case lower == "none" || lower == "":
		return Person{}, nil
	case lower == "me":
		if found = is(func(p Person) bool { return me != 0 && p.ID == me }); len(found) == 0 {
			return Person{}, errors.New("the server does not know your name yet: sign in on the board once")
		}
	case handle.MatchString(asked):
		if found = is(func(p Person) bool { return p.Handle() == asked }); len(found) == 0 {
			return Person{}, fmt.Errorf("%s cannot be assigned here (any more)", asked)
		}
	default:
		found = is(func(p Person) bool {
			return strings.EqualFold(p.Name, asked) || strings.EqualFold(p.numbered(), asked)
		})
	}
	names := func(of []Person, name func(Person) string) string {
		var out []string
		for _, p := range of {
			out = append(out, name(p))
		}
		if more := len(out) - 20; more > 0 {
			out = append(out[:20:20], fmt.Sprintf("and %d more", more))
		}
		return strings.Join(out, ", ")
	}
	switch {
	case len(found) == 1:
		return found[0], nil
	case len(found) > 1:
		return Person{}, fmt.Errorf("%d people are called %q; choose one of %s", len(found), asked, names(found, Person.numbered))
	case len(from) == 0:
		return Person{}, fmt.Errorf("nobody is called %q; only a user of the server can be chosen", asked)
	}
	return Person{}, fmt.Errorf("nobody who can be assigned here is called %q; choose one of %s, or me, or none", asked, names(from, Person.Label))
}

var handle = regexp.MustCompile(`^#[0-9]{1,9}$`)

// Assigned are the people the tasks are assigned to, each once.
func (x *Index) Assigned() []Person {
	var out []Person
	seen := map[Person]bool{}
	for _, f := range x.Files {
		for _, it := range f.Items {
			if p := it.Assignee; p != (Person{}) && !seen[p] {
				seen[p] = true
				out = append(out, p)
			}
		}
	}
	return out
}

// PickAssignees finds the numbers a filter goes by, 0 for nobody. Besides
// those who can be chosen it finds the ones who only still have tasks.
func (x *Index) PickAssignees(choices []string, from []Person, me int) ([]int, error) {
	all := slices.Clone(from)
	for _, p := range x.Assigned() {
		if !slices.ContainsFunc(all, func(have Person) bool { return have.ID == p.ID }) {
			all = append(all, p)
		}
	}
	var out []int
	for _, c := range choices {
		if handle.MatchString(c) { // a link keeps working when nobody has it
			n, err := strconv.Atoi(c[1:])
			if err != nil {
				return nil, err
			}
			out = append(out, n)
			continue
		}
		p, err := PickPerson(c, all, me)
		if err != nil {
			return nil, err
		}
		out = append(out, p.ID)
	}
	return out, nil
}
