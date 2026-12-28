package taskroll

import (
	"path/filepath"
	"slices"
)

// Records is where a project's records are when they are not files in Dir: a
// server's database, which holds several projects. The rules and the stamps
// are the same for both; only reading, writing and giving out ids differ, and
// a database has no generated files.
//
// A File's Path is then only its name, as DataDir("") would have it.
type Records interface {
	// Load returns every file, in the order Load reads a directory, and what
	// they have to do with items that are not in them, read as one.
	Load() ([]*File, Links, error)
	// Write runs fn and saves the change it returns, all of it or, on any
	// error, none. No other write runs in between.
	Write(fn func(w *Writing) (Change, error)) error
	// Reorder is Project.Reorder, whose place names one thing. A write leaves
	// the order as it is, and puts what is new last.
	Reorder(id string, to Place) error
}

// Writing is what a change has to work with while nothing else writes.
type Writing struct {
	Files []*File // every one of the project's
	// Next gives out the next id of a project with a key.
	Next func() (string, error)
	// Find returns the id the item called id goes by now, in any project, or
	// why it cannot be named. Nil where only Files can be asked.
	Find func(id string) (string, error)
	// Person returns the one a choice means, as PickPerson does, of those who
	// can have a task here. Nil where there are no accounts.
	Person func(choice string) (Person, error)
}

func (w *Writing) assignee(choice string) (Person, error) {
	if w.Person == nil {
		return Person{}, ErrNoAccounts
	}
	return w.Person(choice)
}

// Links are what connects a project's items to those that are not in its
// files. A project kept as files has only the archived ones.
type Links struct {
	// Items are what references lead to, by the id they use: an item of
	// another project, an archived one, or one here by a former id.
	Items map[string]Link
	// Dependents are the items of other projects that depend on one here.
	Dependents map[string][]string
	// Unseen are the items here that wait for one the reader may not see. The
	// files do not name it.
	Unseen map[string]bool
	// Former are the ids an item here had before it moved.
	Former map[string][]string
}

// Link is the item a reference leads to.
type Link struct {
	ID   string // what it is called now
	Open bool
}

// Change is what one write saves.
type Change struct {
	Files   []*File  // changed or new; one left out is unchanged
	Archive string   // the archive file Lines are appended to, as 2026-Q4.jsonl
	Lines   []string // archive records, one JSON object each
}

// NewProject is a project whose records are not in files. settings is what
// its settings file would hold.
func NewProject(settings []byte, records Records) (*Project, error) {
	s, err := parseSettings(SettingsFile, settings)
	if err != nil {
		return nil, err
	}
	return &Project{Settings: s, Records: records, settings: settings}, nil
}

// files reads every record, wherever the project keeps them.
func (p *Project) files() ([]*File, error) {
	if p.Records != nil {
		files, _, err := p.Records.Load()
		return files, err
	}
	return load(p.Dir, p.Settings)
}

// keyed reports whether the project's ids are its key and a number.
func (p *Project) keyed() bool { return p.Settings.Key != "" }

// SortFiles puts files in the order Load returns them: the epics as they are
// sorted, or else by number, then the collections by name.
func SortFiles(files []*File) {
	slices.SortStableFunc(files, compareFiles)
}

// withChanged checks the rules that span files over files as changed leaves
// them.
func withChanged(files, changed []*File) error {
	all := slices.Clone(files)
	for _, c := range changed {
		if !slices.ContainsFunc(files, func(f *File) bool { return filepath.Clean(f.Path) == filepath.Clean(c.Path) }) {
			all = append(all, c)
		}
	}
	return Check(all)
}
