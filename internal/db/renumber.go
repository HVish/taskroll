package db

import (
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/hvish/taskroll"
)

var (
	// token is a word an id could be: PAY-003, PAY-003.2, epic-2-billing.
	token = regexp.MustCompile(`[A-Za-z0-9_]+(?:-[A-Za-z0-9_]+)*(?:\.[0-9]+)?`)
	// jsonToken is the same inside a line of JSON, where the letter of an
	// escape is not part of a word.
	jsonToken = regexp.MustCompile(`\\u[0-9a-fA-F]{4}|\\.|` + token.String())
	// archivedTask is a task's line in an archived epic.
	archivedTask = regexp.MustCompile(`</a>\*\*([A-Za-z]+-[0-9]{3}(?:\.[0-9]+)?)\*\*`)
)

// mapping gives the items of a tracker other ids. Whole words that are an
// old id are replaced, and nothing else.
type mapping struct {
	ids   map[string]string
	words map[string]string // the ids and their anchors
}

func newMapping() *mapping {
	return &mapping{ids: map[string]string{}, words: map[string]string{}}
}

func (m *mapping) add(from, to string) {
	m.ids[from] = to
	m.words[from] = to
	// Links to a task are by its lower-case id: epic-2-billing.md#pay-003.
	// An id without a number is lower case itself.
	if anchor := strings.ToLower(from); anchor != from {
		m.words[anchor] = strings.ToLower(to)
	}
}

// single reports an id that is one ordinary word, which text means nothing
// by.
func single(id string) bool { return !strings.Contains(id, "-") }

func (m *mapping) word(w string) string {
	if to, ok := m.words[w]; ok && !single(w) {
		return to
	}
	return w
}

func (m *mapping) text(s string) string    { return token.ReplaceAllStringFunc(s, m.word) }
func (m *mapping) rawJSON(s string) string { return jsonToken.ReplaceAllStringFunc(s, m.word) }

func (m *mapping) item(it taskroll.Item) taskroll.Item {
	refs := func(in []string) []string {
		out := slices.Clone(in)
		for i, r := range out {
			if to, ok := m.ids[r]; ok {
				out[i] = to
			} else {
				out[i] = m.text(r)
			}
		}
		return out
	}
	it.ID = m.ids[it.ID]
	it.Title, it.Description, it.SizeNote = m.text(it.Title), m.text(it.Description), m.text(it.SizeNote)
	it.Intro, it.Outro = m.text(it.Intro), m.text(it.Outro)
	it.Depends, it.Closes = refs(it.Depends), refs(it.Closes)
	it.Notes, it.Comments = slices.Clone(it.Notes), slices.Clone(it.Comments)
	for i, n := range it.Notes {
		it.Notes[i] = m.text(n)
	}
	for i, c := range it.Comments {
		it.Comments[i].Body = m.text(c.Body)
	}
	return it
}

func (m *mapping) files(in []*taskroll.File, schema int) []*taskroll.File {
	var out []*taskroll.File
	for _, f := range in {
		to := &taskroll.File{Path: f.Path}
		if f.IsEpic() {
			to.Epic = m.item(f.Epic)
			to.Epic.Schema = schema
			to.Path = filepath.Join(filepath.Dir(f.Path), to.Epic.ID+".jsonl")
		}
		for _, it := range f.Items {
			to.Items = append(to.Items, m.item(it))
		}
		out = append(out, to)
	}
	return out
}

// archived puts the ids of an archive line in place. The id of the record
// itself may be a single word, which the text of a line keeps.
func (m *mapping) archived(line string) (string, error) {
	id, err := archivedID(line)
	if err != nil {
		return "", err
	}
	line = m.rawJSON(line)
	if single(id) {
		line = strings.Replace(line, `"id":"`+id+`"`, `"id":"`+m.ids[id]+`"`, 1)
	}
	if now, err := archivedID(line); err != nil || now != m.ids[id] {
		return "", fmt.Errorf("the archive record of %s is not written as taskroll writes one", id)
	}
	return line, nil
}

func archivedID(line string) (string, error) {
	var rec taskroll.ArchiveRecord
	err := json.Unmarshal([]byte(line), &rec)
	return rec.ID, err
}

// renumber gives every item of a tracker of format 1 an id of the project
// key: each epic followed by its tasks, then the entries, then what is
// archived. It puts the old ids back into a copy of the result and compares,
// so it either loses nothing or fails.
func renumber(key string, src *source) (*source, error) {
	to, back := newMapping(), newMapping()
	out := &source{}
	give := func(id string) bool {
		if _, ok := to.ids[id]; ok {
			return false
		}
		out.last++
		now := fmt.Sprintf("%s-%d", key, out.last)
		to.add(id, now)
		back.add(now, id)
		out.ids = append(out.ids, [2]string{id, now})
		return true
	}
	for _, epics := range []bool{true, false} {
		for _, f := range src.files {
			if f.IsEpic() == epics {
				for _, it := range f.Records() {
					give(it.ID)
				}
			}
		}
	}
	for _, a := range src.archives {
		for _, line := range a.lines {
			var rec taskroll.ArchiveRecord
			if err := json.Unmarshal([]byte(line), &rec); err != nil {
				return nil, err
			}
			ids := []string{rec.ID}
			if rec.Kind == taskroll.TypeEpic {
				for _, m := range archivedTask.FindAllStringSubmatch(rec.Body, -1) {
					ids = append(ids, m[1])
				}
			}
			for _, id := range ids {
				if give(id) {
					out.archived = append(out.archived, to.ids[id])
				}
			}
		}
	}

	out.files = to.files(src.files, taskroll.KeyedSchema)
	for _, a := range src.archives {
		b := archiveFile{name: a.name}
		for _, line := range a.lines {
			line, err := to.archived(line)
			if err != nil {
				return nil, err
			}
			b.lines = append(b.lines, line)
		}
		out.archives = append(out.archives, b)
	}

	if err := noneTaken(src, to, back); err != nil {
		return nil, err
	}
	if err := same(src.files, back.files(out.files, taskroll.SchemaVersion)); err != nil {
		return nil, fmt.Errorf("with the old ids put back: %w", err)
	}
	for i, a := range out.archives {
		for j, line := range a.lines {
			was, err := back.archived(line)
			if err != nil {
				return nil, err
			}
			if was != src.archives[i].lines[j] {
				return nil, fmt.Errorf("with the old ids put back, archive/%s:%d differs", a.name, j+1)
			}
		}
	}
	return out, nil
}

// noneTaken refuses a tracker whose text already has a word that would now be
// an item's id, because it would come to mean that item.
func noneTaken(src *source, to, back *mapping) error {
	var found []string
	look := func(where, text string, re *regexp.Regexp) {
		for _, w := range re.FindAllString(text, -1) {
			_, now := back.words[w]
			if _, was := to.words[w]; !now || was {
				continue
			}
			if at := where + " mentions " + w; !slices.Contains(found, at) {
				found = append(found, at)
			}
		}
	}
	for _, f := range src.files {
		for _, it := range f.Records() {
			for _, text := range slices.Concat([]string{it.Title, it.Description, it.SizeNote, it.Intro, it.Outro}, it.Depends, it.Closes, it.Notes) {
				look(it.ID, text, token)
			}
			for _, c := range it.Comments {
				look(it.ID, c.Body, token)
			}
		}
	}
	for _, a := range src.archives {
		for _, line := range a.lines {
			look("archive/"+a.name, line, jsonToken)
		}
	}
	if len(found) == 0 {
		return nil
	}
	if more := len(found) - 5; more > 0 {
		found = append(found[:5], fmt.Sprintf("and %d more", more))
	}
	return errors.New("the tracker already uses ids the new project would give out, for something else: " + strings.Join(found, "; ") + ". Choose another key")
}
