// Package taskroll is a work tracker stored as JSONL records in git.
//
// It knows nothing about the project it tracks. What a project decides (its
// sizes, the fields a task line shows, the collections kept beside its epics
// and their vocabularies) is read from taskroll.json in the tracker
// directory, and what a project renders beyond the records plugs in through
// Project's hooks.
package taskroll

import (
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/hvish/taskroll/internal/order"
)

// SchemaVersion is written into every epic record. A reader that meets a
// higher version refuses the file rather than guessing at fields it does not
// know, because a silently dropped field is lost on the next write.
// Collection records carry no schema, so a new schema is always a new
// FormatMajor as well.
//
// A tracker with a project's key writes KeyedSchema instead.
const SchemaVersion = 1

// Item types.
const (
	TypeEpic        = "epic"
	TypeTask        = "task"
	TypeBug         = "bug"
	TypeDebt        = "debt"
	TypeOpportunity = "opportunity"
	TypeWatch       = "watch"
)

// Statuses, in workflow order.
const (
	StatusTodo       = "todo"
	StatusInProgress = "in_progress"
	StatusInReview   = "in_review"
	StatusDone       = "done"
	StatusDropped    = "dropped"
)

var (
	Types    = []string{TypeEpic, TypeTask, TypeBug, TypeDebt, TypeOpportunity, TypeWatch}
	Statuses = []string{StatusTodo, StatusInProgress, StatusInReview, StatusDone, StatusDropped}
)

// Item is one tracker record. Field order here is the serialized key order,
// so it is also the order a reviewer reads a diff in: identity, then what the
// work is, then how it is scheduled, then prose.
type Item struct {
	ID     string `json:"id"`
	Type   string `json:"type"`
	Schema int    `json:"schema,omitempty"` // epic records only
	// Order is an epic's place among the epics, once they have been sorted:
	// a key that compares as text. Tasks are in the order of their lines.
	// Record schema 2.
	Order  string `json:"order,omitempty"`
	Status string `json:"status,omitempty"`
	Title  string `json:"title"`

	Size     string `json:"size,omitempty"`
	SizeNote string `json:"size_note,omitempty"` // text between the size and the first field, e.g. "per card"
	Blocker  bool   `json:"blocker,omitempty"`

	// Depends and Closes hold one entry per comma-separated reference. An
	// entry is usually a bare ID; it may also be an ID with a parenthetical or
	// a prose condition no graph can evaluate, which is kept verbatim so it
	// keeps the task out of the ready queue.
	Depends []string `json:"depends,omitempty"`
	Closes  []string `json:"closes,omitempty"`

	// Notes are short free-text fields shown on the task line.
	Notes  []string          `json:"notes,omitempty"`
	Fields map[string]string `json:"fields,omitempty"` // project-defined, e.g. phase, track
	Labels []string          `json:"labels,omitempty"`
	// Component is the part of the project a task is about, such as the
	// repository it is done in. Record schema 2.
	Component string `json:"component,omitempty"`
	// Assignee is who the task is for; nobody when it is zero. A server fills
	// it in from its accounts. Record schema 2.
	Assignee Person `json:"assignee,omitzero"`
	Done     string `json:"done,omitempty"` // YYYY-MM-DD the work shipped (the PR merge date)

	// Audit trail. Done is the date the work shipped and may be backdated to
	// a merge; ClosedAt is when the record was closed. Velocity reads the
	// first, cycle time the pair CreatedAt to ClosedAt. Records migrated from
	// markdown have neither creation field: that history was never kept.
	CreatedAt string `json:"created_at,omitempty"` // RFC 3339, UTC
	CreatedBy Person `json:"created_by,omitzero"`
	ClosedAt  string `json:"closed_at,omitempty"` // RFC 3339, UTC; set on done or dropped
	ClosedBy  Person `json:"closed_by,omitzero"`

	// Epic records: the markdown before and after the task list, verbatim.
	Intro string `json:"intro,omitempty"`
	Outro string `json:"outro,omitempty"`
	// Archived is the release an epic was archived at; its tasks then live
	// only in the quarterly archive and the rendered file is a tombstone.
	Archived     string `json:"archived,omitempty"`
	ArchivedFile string `json:"archived_file,omitempty"`

	Description string    `json:"description,omitempty"` // markdown
	Comments    []Comment `json:"comments,omitempty"`
}

// Comment is one dated remark on an item.
type Comment struct {
	Date string `json:"date"` // YYYY-MM-DD
	// At is when it was made; empty for one from before this was kept.
	// Record schema 2.
	At     string `json:"at,omitempty"` // RFC 3339, UTC
	Author Person `json:"author,omitzero"`
	Body   string `json:"body"`
}

var (
	idShape    = regexp.MustCompile(`^[A-Za-z]+-[0-9]{3}(?:\.[0-9]+)?$`)
	slugID     = regexp.MustCompile(`^[a-z0-9]+(?:-[a-z0-9]+)*$`)
	epicID     = regexp.MustCompile(`^epic-[0-9]+-[a-z0-9]+(?:-[a-z0-9]+)*$`)
	keyShape   = regexp.MustCompile(`^[A-Z][A-Z0-9]{1,9}$`)
	keyedID    = regexp.MustCompile(`^` + keyedPattern + `$`)
	dayShape   = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}$`)
	labelShape = regexp.MustCompile(`^[a-z0-9]+(?:-[a-z0-9]+)*$`)
	fieldKey   = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)
)

// keyedPattern is an id made of a project's key and a number. The number is
// plain decimal, and short enough for every reader of JSON to hold exactly.
const keyedPattern = `[A-Z][A-Z0-9]{1,9}-[1-9][0-9]{0,14}`

// AllProjects is what every project together is called, in place of a key.
const AllProjects = "ALL"

// ProjectKey is a project's key as it is stored, from one that somebody typed:
// its case never matters. It need not be a good one; see CheckKey.
func ProjectKey(typed string) string { return strings.ToUpper(strings.TrimSpace(typed)) }

// CheckKey says whether key, as stored, can name a project.
func CheckKey(key string) error {
	if !keyShape.MatchString(key) {
		return fmt.Errorf("project key %q must be 2 to 10 capital letters and digits, starting with a letter, e.g. SHOP", key)
	}
	if key == AllProjects {
		return fmt.Errorf("project key %s stands for every project; choose another", AllProjects)
	}
	return nil
}

// Validate checks one record on its own. Cross-record rules (duplicate IDs,
// references) are Check's job.
func (it Item) Validate() error { return it.validate(0) }

// validate is Validate for a record of the given schema. Only an epic's
// record says its own; for another, 0 is either.
func (it Item) validate(schema int) error {
	fail := func(format string, a ...any) error {
		return fmt.Errorf("%s: %w", it.ID, fmt.Errorf(format, a...))
	}
	if !slices.Contains(Types, it.Type) {
		return fail("type %q is not one of %s", it.Type, strings.Join(Types, ", "))
	}
	if strings.TrimSpace(it.Title) == "" {
		return fail("empty title")
	}
	for _, s := range []string{it.Title, it.SizeNote} {
		if strings.ContainsAny(s, "\n\r") {
			return fail("title and size note are one line")
		}
	}
	if it.Component != "" {
		switch {
		case schema == SchemaVersion || !keyedID.MatchString(it.ID):
			return fail("a component needs a tracker of format %s, such as a server's project", KeyedFormat)
		case it.Type != TypeTask && it.Type != TypeBug:
			return fail("only a task has a component")
		case !labelShape.MatchString(it.Component):
			return fail("component %q is not lower-case words joined by hyphens", it.Component)
		}
	}
	if it.Assignee != (Person{}) {
		switch err := CheckPersonName(it.Assignee.Name); {
		case schema == SchemaVersion || !keyedID.MatchString(it.ID):
			return fail("an assignee needs a tracker of format %s, such as a server's project", KeyedFormat)
		case it.Type != TypeTask && it.Type != TypeBug:
			return fail("only a task has an assignee")
		case err != nil:
			return fail("assignee: %w", err)
		}
	}
	if it.Order != "" && (it.Type != TypeEpic || it.Schema != KeyedSchema || !order.Valid(it.Order)) {
		return fail("order %q is not a place among the epics of a tracker of format %s", it.Order, KeyedFormat)
	}
	if it.Type == TypeEpic {
		if it.Schema == KeyedSchema {
			if !keyedID.MatchString(it.ID) {
				return fail("an epic id is KEY-N, such as SHOP-12, in record schema %d", KeyedSchema)
			}
		} else if !epicID.MatchString(it.ID) {
			return fail("an epic id is epic-N-slug")
		}
		if it.Schema == 0 || it.Schema > KeyedSchema {
			return fail("schema %d; this build reads up to %d", it.Schema, KeyedSchema)
		}
		if schema != 0 && it.Schema != schema {
			return fail("record schema %d, in a tracker of record schema %d", it.Schema, schema)
		}
		return nil
	}
	// A slug id is for items that deliberately have no number, such as
	// a watch list: a number implies an owner and a due date.
	plain, keyed := idShape.MatchString(it.ID) || slugID.MatchString(it.ID), keyedID.MatchString(it.ID)
	if schema == KeyedSchema && !keyed {
		return fail("id is not KEY-N, such as SHOP-12")
	}
	if !plain && (!keyed || schema == SchemaVersion) {
		return fail("id is not PREFIX-NNN or a lower-case slug")
	}
	if !slices.Contains(Statuses, it.Status) {
		return fail("status %q is not one of %s", it.Status, strings.Join(Statuses, ", "))
	}
	// Which sizes exist is the tracker's setting; a record only has to
	// carry one in the shape every setting uses.
	if it.Size != "" && !sizeName.MatchString(it.Size) {
		return fail("size %q is not a short upper-case name such as M", it.Size)
	}
	if it.Done != "" && !isDay(it.Done) {
		return fail("done %q is not a YYYY-MM-DD calendar day", it.Done)
	}
	if it.Done != "" && it.Status != StatusDone {
		return fail("has a done date but status %s", it.Status)
	}
	for _, ts := range []string{it.CreatedAt, it.ClosedAt} {
		if ts != "" {
			if _, err := time.Parse(time.RFC3339, ts); err != nil {
				return fail("timestamp %q is not RFC 3339", ts)
			}
		}
	}
	if (it.ClosedAt != "" || it.ClosedBy != (Person{})) && it.Open() {
		return fail("is %s but carries a close stamp", it.Status)
	}
	for _, l := range it.Labels {
		if !labelShape.MatchString(l) {
			return fail("label %q is not lower-case words joined by hyphens", l)
		}
	}
	for k, v := range it.Fields {
		if !fieldKey.MatchString(k) {
			return fail("field name %q is not lower_snake_case", k)
		}
		if strings.ContainsAny(v, "\n\r") {
			return fail("field %s is one line", k)
		}
	}
	for _, list := range [][]string{it.Depends, it.Closes, it.Notes} {
		for _, s := range list {
			if strings.TrimSpace(s) == "" || strings.ContainsAny(s, "\n\r") || strings.Contains(s, " · ") {
				return fail("a reference or note is one non-empty line without ' · ': %q", s)
			}
		}
	}
	for _, c := range it.Comments {
		if !isDay(c.Date) || strings.TrimSpace(c.Body) == "" {
			return fail("a comment needs a YYYY-MM-DD calendar day and a body")
		}
		if c.At == "" {
			continue
		}
		if schema == SchemaVersion || !keyedID.MatchString(it.ID) {
			return fail("a comment's time needs a tracker of format %s, such as a server's project", KeyedFormat)
		}
		if _, err := time.Parse(time.RFC3339, c.At); err != nil {
			return fail("a comment's time %q is not RFC 3339", c.At)
		}
	}
	return nil
}

// HasLabel reports whether the item carries label l.
// isDay reports whether s is a YYYY-MM-DD day that exists: the shape alone
// lets 2026-02-30 through, which no week or month holds.
func isDay(s string) bool {
	if !dayShape.MatchString(s) {
		return false
	}
	_, err := time.Parse(time.DateOnly, s)
	return err == nil
}

func (it Item) HasLabel(l string) bool { return slices.Contains(it.Labels, l) }

// Open reports whether the item still owes work.
func (it Item) Open() bool { return it.Status != StatusDone && it.Status != StatusDropped }

var leadingRef = regexp.MustCompile(`^([A-Za-z]+)-([0-9.]+)\b`)

// RefIDs splits references into those naming an item and prose conditions.
// known is the set of ID prefixes in use, so `epic-3` or `NFR-001` in a
// dependency reads as prose rather than as an item nobody can find.
func RefIDs(refs []string, known map[string]bool) (ids, prose []string) {
	for _, r := range refs {
		r = strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(r), "."))
		if r == "" || r == "-" {
			continue
		}
		if m := leadingRef.FindStringSubmatch(r); m != nil && known[m[1]] {
			ids = append(ids, m[1]+"-"+strings.TrimSuffix(m[2], "."))
			continue
		}
		prose = append(prose, r)
	}
	return ids, prose
}

// Numbered reports whether id is numbered, in a series or by a project's
// key, rather than a slug.
func Numbered(id string) bool { return idShape.MatchString(id) || keyedID.MatchString(id) }

// Keyed splits an id made of a project's key and a number.
func Keyed(id string) (key string, n int, ok bool) {
	if !keyedID.MatchString(id) {
		return "", 0, false
	}
	key, num, _ := strings.Cut(id, "-")
	n, err := strconv.Atoi(num)
	return key, n, err == nil
}

// keyedRef is an entry of depends or closes that names an item by a
// project's key and a number: the id, and any words after it.
var keyedRef = regexp.MustCompile(`^(` + keyedPattern + `)(?:$|[ ,;:(/.])`)

// KeyedRef is the id a reference leads with, where ids are made of a
// project's key.
func KeyedRef(ref string) (string, bool) {
	if m := keyedRef.FindStringSubmatch(strings.TrimSuffix(strings.TrimSpace(ref), ".")); m != nil {
		return m[1], true
	}
	return "", false
}

// typedRef is keyedRef in any case, as somebody types it.
var typedRef = regexp.MustCompile(`(?i)` + keyedRef.String())

// upperRef spells the id a reference leads with as ids are stored. The words
// after it stay as they are typed.
func upperRef(ref string) string { return typedRef.ReplaceAllStringFunc(ref, strings.ToUpper) }

// MapText returns a copy of the item with every place that can hold words
// rewritten: text by text, and what it depends on and closes by ref. The id,
// and what only ever holds a value of its own kind, stay. TestMapText fails
// for a field that is neither.
func (it Item) MapText(text, ref func(string) string) Item {
	each := func(in []string, fn func(string) string) []string {
		out := slices.Clone(in)
		for i, s := range out {
			out[i] = fn(s)
		}
		return out
	}
	for _, s := range []*string{&it.Title, &it.SizeNote, &it.Intro, &it.Outro, &it.Description} {
		*s = text(*s)
	}
	it.Depends, it.Closes, it.Notes = each(it.Depends, ref), each(it.Closes, ref), each(it.Notes, text)
	it.Fields = maps.Clone(it.Fields)
	for k, v := range it.Fields {
		it.Fields[k] = text(v)
	}
	it.Comments = slices.Clone(it.Comments)
	for i := range it.Comments {
		it.Comments[i].Body = text(it.Comments[i].Body)
	}
	return it
}

// Prefix returns the ID series of an item ID: "SEC" for "SEC-011", and ""
// for a slug.
func Prefix(id string) string {
	if !Numbered(id) {
		return ""
	}
	if key, _, ok := Keyed(id); ok {
		return key
	}
	if m := leadingRef.FindStringSubmatch(id); m != nil {
		return m[1]
	}
	return ""
}
