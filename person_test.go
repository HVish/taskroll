package taskroll

import (
	"errors"
	"strings"
	"testing"
)

func TestCheckPersonName(t *testing.T) {
	for name, ok := range map[string]bool{
		"robin": true, "Åsa Öberg-Ek": true, "山田": true, "@robin": true, "robin @ work": true, "": false, " robin": false,
		"robin@example.com": false, "Robin <robin@example.com>": false, "a\nb": false, "a\u202eb": false, "robin\u3164": false, "robin\ufe0f": false, "robin\u2800": false,
		"#3": false, "robin#3": false, "Me": false, "none": false, "Mel": true, "C# robin": true, "account 3": true, strings.Repeat("x", 101): false,
	} {
		if err := CheckPersonName(name); (err == nil) != ok {
			t.Errorf("%q: %v", name, err)
		}
	}
}

// Files have no accounts. A name that came with an export is kept.
func TestAssigneeInARepository(t *testing.T) {
	p := keyed(t)
	id := ""
	if err := p.Store("ana").Mutate(func(files []*File) ([]*File, error) {
		for _, f := range files {
			for i := range f.Items {
				if it := &f.Items[i]; it.Type == TypeTask && it.Open() {
					it.Assignee.Name, id = "robin", it.ID
					return []*File{f}, nil
				}
			}
		}
		return nil, errors.New("no open task")
	}); err != nil {
		t.Fatal(err)
	}
	who, title := "robin", "Another title"
	if _, err := p.Edit("ana", id, Edit{Assignee: &who}); !errors.Is(err, ErrNoAccounts) {
		t.Error(err)
	}
	it, err := p.Edit("ana", id, Edit{Title: &title})
	if err != nil || it.Assignee.Name != "robin" {
		t.Errorf("%+v %v", it.Assignee, err)
	}
	if x, err := p.Index(); err != nil || Check(x.Files) != nil {
		t.Errorf("%v %v", err, Check(x.Files))
	}
	x, err := p.Index()
	if err != nil {
		t.Fatal(err)
	}
	some := x.List(Filter{Assignees: []int{0}, All: true})
	for _, it := range some {
		if it.Type != TypeTask && it.Type != TypeBug {
			t.Errorf("%s, a %s, is listed as a task of nobody", it.ID, it.Type)
		}
	}
	if len(some) == 0 || len(some) == len(x.List(Filter{All: true})) {
		t.Error("too little to test with")
	}
	for _, bad := range []func(it *Item){
		func(it *Item) { it.Assignee.Name = "robin@example.com" },
		func(it *Item) { it.ID = "PAY-001" },
		func(it *Item) { it.Type = TypeEpic },
	} {
		broken := it
		bad(&broken)
		if err := broken.Validate(); err == nil || !strings.Contains(err.Error(), "assignee") && !strings.Contains(err.Error(), "name") {
			t.Errorf("%+v: %v", broken.Assignee, err)
		}
	}
}
