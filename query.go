package taskroll

import (
	"slices"
	"strings"
)

// Index joins the records of every file for queries.
type Index struct {
	Files []*File
	byID  map[string]Item
	epic  map[string]string
	known map[string]bool
	// external holds items the store does not own yet (debt, watch and
	// opportunity entries still in markdown), as id → closed.
	external map[string]bool
	// dependents is the reverse of Depends, resolved to IDs.
	dependents map[string][]string

	// The rest is for ids made of a project's key, where a reference can lead
	// to an epic, to another project and to a former id.
	keyed bool
	epics map[string]*File
	links Links
}

// NewIndex builds the index. external may be nil.
func NewIndex(files []*File, external map[string]bool) *Index {
	return newIndex(files, external, false, Links{})
}

// LinkedIndex indexes files whose ids are made of a project's key, of one
// project or several, with what links them to the items that are not there.
func LinkedIndex(files []*File, links Links) *Index {
	return newIndex(files, nil, true, links)
}

func newIndex(files []*File, external map[string]bool, keyed bool, links Links) *Index {
	x := &Index{Files: files, byID: map[string]Item{}, epic: map[string]string{}, known: map[string]bool{}, external: external, dependents: map[string][]string{},
		keyed: keyed, epics: map[string]*File{}, links: links}
	for id := range external {
		if p := Prefix(id); p != "" {
			x.known[p] = true
		}
	}
	for _, f := range files {
		for _, it := range f.Items {
			x.byID[it.ID] = it
			x.epic[it.ID] = f.Epic.ID
			if p := Prefix(it.ID); p != "" {
				x.known[p] = true
			}
		}
	}
	if keyed {
		for _, f := range files {
			if f.IsEpic() {
				x.epics[f.Epic.ID] = f
			}
			for _, it := range f.Records() {
				x.known[Prefix(it.ID)] = true
			}
		}
	}
	for _, f := range files {
		for _, it := range f.Items {
			for _, d := range x.waitsFor(it) {
				x.dependents[d] = append(x.dependents[d], it.ID)
			}
		}
	}
	for id, more := range links.Dependents {
		x.dependents[id] = append(x.dependents[id], more...)
	}
	return x
}

// waitsFor is the items an item depends on.
func (x *Index) waitsFor(it Item) []string {
	if !x.keyed {
		ids, _ := RefIDs(it.Depends, x.known)
		return ids
	}
	var ids []string
	for _, ref := range it.Depends {
		if l, ok := x.lead(ref); ok && !slices.Contains(ids, l.ID) {
			ids = append(ids, l.ID)
		}
	}
	return ids
}

// lead is the item a reference leads to where ids are made of a project's
// key. An id of a project here that nobody can find counts as open work, as
// in Blockers; anything else is a condition in words.
func (x *Index) lead(ref string) (Link, bool) {
	id, ok := KeyedRef(ref)
	if !ok {
		return Link{}, false
	}
	if it, ok := x.byID[id]; ok {
		return Link{id, it.Open()}, true
	}
	if f, ok := x.epics[id]; ok {
		return Link{id, f.EpicOpen()}, true
	}
	if l, ok := x.links.Items[id]; ok {
		return l, true
	}
	return Link{id, true}, x.known[Prefix(id)]
}

// EpicOpen reports whether an epic still owes work: it is not archived, and
// has open tasks or none that is done.
func (f *File) EpicOpen() bool {
	if f.Epic.Archived != "" {
		return false
	}
	done := false
	for _, it := range f.Items {
		if it.Open() {
			return true
		}
		done = done || it.Status == StatusDone
	}
	return !done
}

// Get returns an item by id. Where an epic is numbered like any item, it is
// one of them.
func (x *Index) Get(id string) (Item, bool) {
	if it, ok := x.byID[id]; ok {
		return it, true
	}
	id = strings.ToUpper(id)
	if f, ok := x.epics[id]; ok {
		return f.Epic, true
	}
	it, ok := x.byID[id]
	return it, ok
}

// Former returns the ids an item had before it moved from another project.
func (x *Index) Former(id string) []string { return x.links.Former[id] }

// EpicOf returns the epic id an item belongs to.
func (x *Index) EpicOf(id string) string { return x.epic[id] }

// Dependents returns the items that depend on id.
func (x *Index) Dependents(id string) []string { return x.dependents[id] }

// Ref returns the item a reference names, if it names one there is.
func (x *Index) Ref(ref string) (string, bool) {
	if x.keyed {
		l, ok := x.lead(ref)
		_, linked := x.links.Items[l.ID]
		_, here := x.Get(l.ID)
		return l.ID, ok && (here || linked)
	}
	ids, _ := RefIDs([]string{ref}, x.known)
	if len(ids) == 0 {
		return "", false
	}
	_, ok := x.byID[ids[0]]
	return ids[0], ok
}

// Blockers returns an item's unmet dependencies: IDs not yet closed (an ID
// nobody can find counts, since treating it as met would hide a tracker bug)
// and prose conditions, which only a person can clear.
func (x *Index) Blockers(it Item) (ids, prose []string) {
	if x.keyed {
		for _, ref := range it.Depends {
			if l, ok := x.lead(ref); !ok {
				prose = append(prose, ref)
			} else if l.Open && !slices.Contains(ids, l.ID) {
				ids = append(ids, l.ID)
			}
		}
		if x.links.Unseen[it.ID] {
			prose = append(prose, unseenBlocker)
		}
		return ids, prose
	}
	refs, prose := RefIDs(it.Depends, x.known)
	for _, id := range refs {
		if dep, ok := x.byID[id]; ok {
			if dep.Open() {
				ids = append(ids, id)
			}
			continue
		}
		if closed, ok := x.external[id]; ok && closed {
			continue
		}
		ids = append(ids, id)
	}
	return ids, prose
}

// unseenBlocker stands for work the reader may not see.
const unseenBlocker = "work you cannot see"

// Ready reports an open, not-yet-started item with nothing blocking it.
func (x *Index) Ready(it Item) bool {
	if it.Status != StatusTodo {
		return false
	}
	ids, prose := x.Blockers(it)
	return len(ids) == 0 && len(prose) == 0
}

// Filter selects items. Empty fields match everything; a list matches when
// the item has any of its values.
type Filter struct {
	Types    []string
	Statuses []string
	Epics    []string // epic id, or a prefix such as "epic-3" or "epic-3-attendance"
	Labels   []string // the item must carry every one
	// Components match a task's component.
	Components []string
	// Assignees match who a task is for, by number; 0 is a task of nobody.
	Assignees []int
	Sizes     []string
	Fields    map[string]string
	Ready     bool
	Blocked   bool
	DependsOn string
	Text      string // case-insensitive substring of id, title, notes or description
	All       bool   // include done and dropped; otherwise open items only
}

// List returns the matching items in file order.
func (x *Index) List(f Filter) []Item {
	var out []Item
	for _, file := range x.Files {
		for _, it := range file.Items {
			if x.match(it, file.Epic.ID, f) {
				out = append(out, it)
			}
		}
	}
	return out
}

func (x *Index) match(it Item, epic string, f Filter) bool {
	if !f.All && len(f.Statuses) == 0 && !it.Open() {
		return false
	}
	if len(f.Types) > 0 && !slices.Contains(f.Types, it.Type) {
		return false
	}
	if len(f.Statuses) > 0 && !slices.Contains(f.Statuses, it.Status) {
		return false
	}
	if len(f.Sizes) > 0 && !slices.Contains(f.Sizes, it.Size) {
		return false
	}
	if len(f.Epics) > 0 && !slices.ContainsFunc(f.Epics, func(e string) bool {
		if _, _, keyed := Keyed(epic); keyed && strings.EqualFold(epic, e) {
			return true
		}
		return epic == e || strings.HasPrefix(epic, e+"-")
	}) {
		return false
	}
	for _, l := range f.Labels {
		if !it.HasLabel(l) {
			return false
		}
	}
	if len(f.Components) > 0 && !slices.Contains(f.Components, it.Component) {
		return false
	}
	if len(f.Assignees) > 0 && (it.Type != TypeTask && it.Type != TypeBug || !slices.Contains(f.Assignees, it.Assignee.ID)) {
		return false
	}
	for k, v := range f.Fields {
		if !strings.EqualFold(it.Fields[k], v) {
			return false
		}
	}
	if f.Ready && !x.Ready(it) {
		return false
	}
	if f.Blocked {
		ids, prose := x.Blockers(it)
		if !it.Open() || len(ids)+len(prose) == 0 {
			return false
		}
	}
	if f.DependsOn != "" {
		if !slices.Contains(x.waitsFor(it), strings.ToUpper(f.DependsOn)) {
			return false
		}
	}
	if f.Text != "" {
		hay := strings.ToLower(strings.Join(slices.Concat([]string{it.ID, it.Title, it.Description}, it.Notes, x.Former(it.ID)), " "))
		if !strings.Contains(hay, strings.ToLower(f.Text)) {
			return false
		}
	}
	return true
}

// EpicSummary is one row of the epic list.
type EpicSummary struct {
	ID       string `json:"id"`
	Title    string `json:"title"`
	Archived string `json:"archived,omitempty"`
	Open     int    `json:"open"`
	Done     int    `json:"done"`
	Ready    int    `json:"ready"`
	Blocked  int    `json:"blocked"`
}

// Epics summarises every epic.
func (x *Index) Epics() []EpicSummary {
	var out []EpicSummary
	for _, f := range x.Files {
		if !f.IsEpic() {
			continue
		}
		s := EpicSummary{ID: f.Epic.ID, Title: f.Epic.Title, Archived: f.Epic.Archived}
		for _, it := range f.Items {
			switch it.Status {
			case StatusDone:
				s.Done++
			case StatusDropped:
			default:
				s.Open++
				if x.Ready(it) {
					s.Ready++
				} else if ids, prose := x.Blockers(it); len(ids)+len(prose) > 0 {
					s.Blocked++
				}
			}
		}
		out = append(out, s)
	}
	return out
}
