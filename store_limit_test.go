package taskroll

import (
	"path/filepath"
	"strings"
	"testing"
)

// A record too long to read back is refused before it is written.
func TestSaveRefusesWhatWouldNotRead(t *testing.T) {
	f := &File{Path: filepath.Join(t.TempDir(), "epic-1-x.jsonl"), Epic: Item{ID: "epic-1-x", Type: TypeEpic, Schema: SchemaVersion, Title: "X"}}
	for _, n := range []int{maxRecord - 200, maxRecord} {
		f.Items = []Item{{ID: "X-001", Type: TypeTask, Status: StatusTodo, Title: "t", Description: strings.Repeat("x", n)}}
		err := f.Save()
		if n < maxRecord {
			if err != nil {
				t.Fatal(err)
			}
		} else if err == nil || !strings.Contains(err.Error(), "X-001 would be larger") {
			t.Errorf("%d bytes: %v", n, err)
		}
		if _, err := LoadFile(f.Path); err != nil {
			t.Errorf("does not read back: %v", err)
		}
	}
}
