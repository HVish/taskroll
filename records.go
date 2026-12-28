package taskroll

import (
	"path/filepath"
	"slices"
)

// Records is where a project's records are when they are not files in Dir: a
// server's database. The rules, the ids and the stamps are the same for both;
// only reading and writing differ, and a database has no generated files.
//
// A File's Path is then only its name, as DataDir("") would have it.
type Records interface {
	// Load returns every file, in the order Load reads a directory.
	Load() ([]*File, error)
	// Write runs fn on every file and saves the change it returns, all of it
	// or, on any error, none. No other write runs in between.
	Write(fn func(files []*File) (Change, error)) error
	// Archived returns the lines of every archive file.
	Archived() ([]string, error)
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
		return p.Records.Load()
	}
	return Load(p.Dir)
}

// SortFiles puts files in the order Load returns them: the epics by number,
// then the collections by name.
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
