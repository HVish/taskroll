package taskroll

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

var (
	seriesShape = regexp.MustCompile(`^[A-Za-z]+$`)
	idParts     = regexp.MustCompile(`^([A-Za-z]+)-([0-9]{3}(?:\.[0-9]+)?)$`)
	boldID      = regexp.MustCompile(`\*\*([A-Za-z]+-[0-9.]+)\*\*`)
	jsonID      = regexp.MustCompile(`"?id"?:\s*"?([A-Za-z]+-[0-9.]+)"?`)
)

// issuedPattern finds where a file records that an id, whose own pattern is
// put for ID, was given out by a project's key: a record, a task line in an
// archived epic (with its markup escaped or not), a dropped task of one, and
// the note of a task that moved away. Other mentions do not count, because
// the numbers have no end: a stray SHOP-20261231 in a description would use
// up everything before it.
//
// These places are looked for in the text only where the text is of another
// branch or does not read. A person can write </a>**SHOP-9** in a description,
// so what does read is read as what it is; see ArchivedIDs.
const issuedPattern = `(^[{]"id":"|</a>[*][*]|u003e[*][*])ID|"body":"Moved ID to [A-Z0-9]+-[0-9]+ as [A-Z0-9]+-[0-9]+[.]"|[{,]"ID":"` + StatusDropped + `"`

var issuedID = regexp.MustCompile(`(?m)` + strings.ReplaceAll(issuedPattern, "ID", "("+keyedPattern+`)\b`))

func issuedIn(text string, add func(id string)) {
	for _, m := range issuedID.FindAllStringSubmatch(text, -1) {
		add(m[2] + m[3] + m[4]) // whichever matched
	}
}

// ArchivedIDs are the ids of what was archived in a tracker of format 2: the
// entries, the epics and the epics' tasks.
func (p *Project) ArchivedIDs() (map[string]bool, error) {
	archives, err := p.archives()
	if err != nil {
		return nil, err
	}
	ids := map[string]bool{}
	for _, text := range archives {
		for line := range strings.Lines(text) {
			var rec ArchiveRecord
			if err := json.Unmarshal([]byte(line), &rec); err != nil {
				issuedIn(line, func(id string) { ids[id] = true })
				continue
			}
			ids[rec.ID] = true
			if rec.Kind != TypeEpic {
				continue
			}
			for _, m := range archivedTask.FindAllStringSubmatch(rec.Body, -1) {
				ids[m[1]] = true
			}
			for id, status := range rec.Meta {
				if status == StatusDropped {
					ids[id] = true
				}
			}
		}
	}
	return ids, nil
}

// archivedTask is a task's line in the body of an archived epic. No line of
// its description can start so; see epicText.
var archivedTask = regexp.MustCompile(`(?m)^- \[[ x]\] <a id="[^"]*"></a>\*\*(` + keyedPattern + `)\*\*`)

// MaxNumber is far above any number a tracker reaches by counting. One above
// it was written by somebody, not given out.
const MaxNumber = 1_000_000_000

// UsedIDs collects every id the tracker has ever issued: every record
// (dropped ones included, since their ids stay spent), the quarterly archive,
// which holds archived epics' tasks and closed entries, and whatever the
// project's Reserved hook adds. Reusing an id would silently join two pieces
// of work in every view that joins on it.
func (p *Project) UsedIDs() (map[string]bool, error) {
	files, err := p.files()
	if err != nil {
		return nil, err
	}
	return p.usedIn(files)
}

// usedIn is UsedIDs for records already loaded, as they are inside a write.
func (p *Project) usedIn(files []*File) (map[string]bool, error) {
	used := map[string]bool{}
	for _, f := range files {
		for _, it := range f.Records() {
			used[it.ID] = true
		}
	}
	switch {
	case p.Records != nil: // which counts for itself
	case p.keyed():
		archived, err := p.ArchivedIDs()
		if err != nil {
			return nil, err
		}
		maps.Copy(used, archived)
		// A task that went to another project left its id spent.
		for _, f := range files {
			for _, c := range f.Epic.Comments {
				if m := movedAwayNote.FindStringSubmatch(c.Body); m != nil {
					used[m[1]] = true
				}
			}
		}
	default:
		archives, err := p.archives()
		if err != nil {
			return nil, err
		}
		for _, text := range archives {
			for _, re := range []*regexp.Regexp{boldID, jsonID} {
				for _, m := range re.FindAllStringSubmatch(text, -1) {
					used[m[1]] = true
				}
			}
		}
	}
	if p.Reserved != nil {
		more, err := p.Reserved()
		if err != nil {
			return nil, err
		}
		maps.Copy(used, more)
	}
	return used, nil
}

// archives returns the text of the archive, in as many pieces as it is kept.
func (p *Project) archives() ([]string, error) {
	paths, err := filepath.Glob(filepath.Join(p.Dir, "archive", "*"))
	if err != nil {
		return nil, err
	}
	var out []string
	for _, path := range paths {
		raw, err := os.ReadFile(path)
		if err != nil {
			return nil, err
		}
		out = append(out, string(raw))
	}
	return out, nil
}

// elsewhere is ElsewhereIDs, for a project that can have an elsewhere: other
// branches hold only files.
func (p *Project) elsewhere() (map[string]bool, error) {
	if p.Records != nil {
		return nil, nil
	}
	if p.keyed() {
		return elsewhereIDs(p.Dir, strings.ReplaceAll(issuedPattern, "ID", p.Settings.Key+"-[1-9][0-9]*"), issuedIn)
	}
	return ElsewhereIDs(p.Dir)
}

// nextKeyed is the next id of a tracker with a project's key: one past every
// number given out, here and on every other branch and worktree. A server
// keeps a counter instead.
func (p *Project) nextKeyed(files []*File) (string, error) {
	used, err := p.usedIn(files)
	if err != nil {
		return "", err
	}
	elsewhere, err := p.elsewhere()
	if err != nil {
		return "", err
	}
	maps.Copy(used, elsewhere)
	return fmt.Sprintf("%s-%d", p.Settings.Key, highestKeyed(used, p.Settings.Key)+1), nil
}

func highestKeyed(ids map[string]bool, key string) int {
	highest := 0
	for id := range ids {
		if k, n, ok := Keyed(id); ok && k == key && n <= MaxNumber {
			highest = max(highest, n)
		}
	}
	return highest
}

// NextID returns one past the highest whole number a series has ever issued.
// It does not fill gaps: an id that has been used is spent. It also counts
// past every id another branch or worktree holds, so two branches filing
// into one series at once get different numbers.
//
// In a tracker with a project's key there are no series, and series is
// ignored.
func (p *Project) NextID(series string) (string, error) {
	files, err := p.files()
	if err != nil {
		return "", err
	}
	if p.keyed() {
		return p.nextKeyed(files)
	}
	return p.nextIn(files, series)
}

func (p *Project) nextIn(files []*File, series string) (string, error) {
	if !seriesShape.MatchString(series) {
		return "", fmt.Errorf("series %q is not a bare prefix such as R or FE", series)
	}
	series = strings.ToUpper(series)
	used, err := p.usedIn(files)
	if err != nil {
		return "", err
	}
	if !hasSeries(used, series) {
		return "", fmt.Errorf("series %q has no existing item to number from; file the first one with --id %s-001", series, series)
	}
	elsewhere, err := p.elsewhere()
	if err != nil {
		return "", err
	}
	maps.Copy(used, elsewhere)
	width, highest := 3, 0
	for id := range used {
		m := idParts.FindStringSubmatch(id)
		if m == nil || !strings.EqualFold(m[1], series) {
			continue
		}
		whole := strings.SplitN(m[2], ".", 2)[0]
		if n, err := strconv.Atoi(whole); err == nil && n > highest {
			highest, width = n, len(whole)
		}
	}
	return fmt.Sprintf("%s-%0*d", series, width, highest+1), nil
}

// nextOrFirst is NextID for a series a collection owns, which starts at 001.
func (p *Project) nextOrFirst(files []*File, series string) (string, error) {
	used, err := p.usedIn(files)
	if err != nil {
		return "", err
	}
	if !hasSeries(used, series) {
		return series + "-001", nil
	}
	return p.nextIn(files, series)
}

func hasSeries(ids map[string]bool, series string) bool {
	for id := range ids {
		if m := idParts.FindStringSubmatch(id); m != nil && strings.EqualFold(m[1], series) {
			return true
		}
	}
	return false
}

// MergeReserved is what an id the merge driver renumbers must not collide
// with: every id the working tree has issued and every id other branches and
// worktrees hold. Midway through a merge another records file can hold git's
// conflict markers, which Load refuses; the working tree is then read as
// text, which over-reserves at worst.
func (p *Project) MergeReserved() (map[string]bool, error) {
	used, err := p.UsedIDs()
	if err != nil {
		used = map[string]bool{}
		find := idsIn
		if p.keyed() {
			find = issuedIn
		}
		if err := scanIDs(p.Dir, find, used); err != nil {
			return nil, err
		}
		if p.Reserved != nil {
			more, err := p.Reserved()
			if err != nil {
				return nil, err
			}
			maps.Copy(used, more)
		}
	}
	elsewhere, err := p.elsewhere()
	if err != nil {
		return nil, err
	}
	maps.Copy(used, elsewhere)
	return used, nil
}
