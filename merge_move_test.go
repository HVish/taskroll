package taskroll

import (
	"strings"
	"testing"
)

// movedNote is what D-002 leaves on its epic when it moves away.
func movedNote(to string) Comment {
	return Comment{Date: "2026-10-01", Author: Person{Name: "ana"}, Body: "Moved D-002 to " + to + "."}
}

func demoFile(t *testing.T, notes []Comment, items ...Item) []byte {
	t.Helper()
	raw, err := Encode(&File{Epic: Item{ID: "epic-1-demo", Type: TypeEpic, Schema: SchemaVersion, Title: "Demo", Comments: notes}, Items: items})
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func TestMergeMove(t *testing.T) {
	a, b := task("D-001", "a"), task("D-002", "b")
	edited := b
	edited.Status = StatusInProgress
	base := demoFile(t, nil, a, b)
	left := demoFile(t, []Comment{movedNote("epic-2-other")}, a)
	arrived := b
	arrived.Comments = []Comment{{Date: "2026-10-01", Author: Person{Name: "ana"}, Body: "Moved from epic-2-other to epic-1-demo."}}
	arrivedEdited := arrived
	arrivedEdited.Title = "b, renamed"
	arrivedEdited.Comments = []Comment{arrived.Comments[0], {Date: "2026-10-02", Body: "ready"}}
	arrivedTalk := arrived
	arrivedTalk.Comments = arrivedEdited.Comments
	archived, err := Encode(&File{Epic: Item{ID: "epic-1-demo", Type: TypeEpic, Schema: SchemaVersion, Title: "Demo", Archived: "v1"}})
	if err != nil {
		t.Fatal(err)
	}

	for name, c := range map[string]struct {
		base, ours, theirs []byte
		want               string
		says               []string // one per conflict; none means a clean merge
	}{
		"moved, untouched on the other side": {base, left, demoFile(t, nil, a, b, task("D-003", "c")), "D-001,D-003", nil},
		"moved on ours, edited on theirs":    {base, left, demoFile(t, nil, a, edited), "D-001,D-002.2", []string{"D-002 moved to epic-2-other on our side and changed here on theirs (status); that version is now D-002.2"}},
		"moved on theirs, edited on ours":    {base, demoFile(t, nil, a, edited), left, "D-001,D-002.2", []string{"on their side and changed here on ours (status)"}},
		"moved to two epics":                 {base, left, demoFile(t, []Comment{movedNote("epic-3-third")}, a), "D-001", []string{"epic-2-other on our side and to epic-3-third on theirs"}},
		"moved to one epic on both sides":    {base, left, demoFile(t, []Comment{movedNote("epic-2-other"), {Date: "2026-10-02", Body: "x"}}, a), "D-001", nil},
		"moved, and archived":                {base, left, archived, "", []string{"archived"}},
		"arrived on one side":                {demoFile(t, nil, a), demoFile(t, nil, a, arrived), demoFile(t, nil, a, task("D-003", "c")), "D-001,D-002,D-003", nil},
		"arrived on both, one commented":     {demoFile(t, nil, a), demoFile(t, nil, a, arrived), demoFile(t, nil, a, arrivedTalk), "D-001,D-002", nil},
		"arrived on both, one edited":        {demoFile(t, nil, a), demoFile(t, nil, a, arrived), demoFile(t, nil, a, arrivedEdited), "D-001,D-002", []string{"moved here on both sides and differs (title)"}},
		"passed through on ours":             {demoFile(t, nil, a), left, demoFile(t, nil, a, arrived), "D-001,D-002.2", []string{"came here on theirs"}},
	} {
		t.Run(name, func(t *testing.T) {
			res, err := Merge(c.base, c.ours, c.theirs, MergeOptions{})
			if err != nil {
				t.Fatal(err)
			}
			if got := ids(mergedItems(t, res)); got != c.want {
				t.Errorf("items %s, want %s", got, c.want)
			}
			if len(res.Conflicts) < len(c.says) || (len(c.says) == 0 && len(res.Conflicts) > 0) {
				t.Fatalf("conflicts: %v", res.Conflicts)
			}
			for i, s := range c.says {
				if !strings.Contains(res.Conflicts[i], s) {
					t.Errorf("conflict %q lacks %q", res.Conflicts[i], s)
				}
			}
		})
	}

	// Nothing of the edit is lost to a person who does not read: the version
	// under its own id holds it, and says what it is.
	res, err := Merge(base, left, demoFile(t, nil, a, edited), MergeOptions{Reserved: map[string]bool{"D-002.2": true}})
	if err != nil {
		t.Fatal(err)
	}
	kept := mergedItems(t, res)[1]
	if kept.ID != "D-002.1002" || kept.Status != StatusInProgress || len(kept.Comments) != 1 || !strings.Contains(kept.Comments[0].Body, "then drop D-002.1002") {
		t.Fatalf("kept: %+v", kept)
	}
	res, err = Merge(demoFile(t, nil, a), demoFile(t, nil, a, arrived), demoFile(t, nil, a, arrivedEdited), MergeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if got := mergedItems(t, res)[1]; got.Title != "b" || len(got.Comments) != 3 || !strings.Contains(got.Comments[2].Body, "b, renamed") {
		t.Fatalf("both sides' comments and their version: %+v", got)
	}

	// A move that is part of the base says nothing about this merge: the
	// task came back since, and one side deleted it by hand.
	old := []Comment{movedNote("epic-2-other")}
	res, err = Merge(demoFile(t, old, a, b), demoFile(t, old, a), demoFile(t, old, a, edited), MergeOptions{})
	if err != nil || ids(mergedItems(t, res)) != "D-001,D-002" || len(res.Conflicts) != 1 {
		t.Fatalf("an old move: %v %v", res.Conflicts, err)
	}
}
