package taskroll

import (
	"bytes"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// MergeResult is the outcome of a record-level three-way merge.
type MergeResult struct {
	Data []byte
	// Conflicts are the changes both sides made differently. Each was
	// resolved to ours so the file still decodes; the caller reports them and
	// fails the merge so a person looks.
	Conflicts []string
	// Renamed maps an ID both sides added for different work to the ID the
	// renumbered side's item was given.
	Renamed map[string]string
}

// MergeOptions carries what one file's three versions cannot tell Merge.
type MergeOptions struct {
	// Reserved IDs are issued elsewhere (other files, other branches); a
	// renumbered item goes past them.
	Reserved map[string]bool
	// Mainline is the file as the default branch has it, empty when unknown.
	// A colliding record found there unchanged is published: people have
	// seen its ID, so it keeps it and the other side is renumbered.
	Mainline []byte
	// Key is the project's key in a tracker of format 2. An epic's file shows
	// it; a collection's cannot.
	Key string
	// Today dates the comments a conflict leaves on its record; empty means
	// the local date.
	Today string
}

// mergeAuthor signs the comments the merge driver leaves.
const mergeAuthor = "merge driver"

// Merge combines two edits of one JSONL file record by record. Git's line
// merge conflicts whenever both sides touch neighbouring lines, which is
// every time two branches append to one epic; keyed by ID, those are two
// independent additions.
//
//   - A record changed on one side takes that side.
//   - A record changed on both sides merges field by field: lists (labels,
//     depends, closes, notes, comments) take both sides' additions and
//     removals, the fields map merges per key, and anything else changed
//     differently on both sides is a conflict.
//   - Status and its stamps (done, closed_at, closed_by) merge as one unit,
//     since mixing them would describe a state neither side was in.
//   - Whatever a conflict resolves away is kept as a comment on the record:
//     the losing side's whole record, or the renumbering. The merge still
//     fails for a person to look, but one who runs `git add` without
//     reading loses nothing.
//   - An ID both sides added for different work is renumbered on one side,
//     past every reserved ID and every ID in the three versions, with that
//     side's references to it rewritten. Theirs is renumbered unless theirs
//     is the published record (see MergeOptions.Mainline): in `git merge
//     feature` and in a rebase theirs is the new work, but in a `git pull`
//     theirs is what is already on the default branch. References in other
//     files are not visible here, so the caller reports the renumbering.
//   - A task moved to another epic on one side and changed here on the other
//     cannot be merged here: the task is in a file this merge does not see.
//     Keeping it here would put one id in two files, so the changed version
//     stays under an id of its own (PAY-003.1 for PAY-003), as a conflict.
//   - In a tracker of format 2 the id of its own is a free number, and so is
//     every other id given out here.
//   - A task moved to this epic on both sides is one task, not two that
//     share an id. One moved to different epics is in both of their files,
//     which only a person can settle, so it is a conflict too.
//
// Records keep ours' order, or theirs' where only that side sorted them, and
// theirs' new records follow in their order. Both having sorted them is a
// conflict, which keeps ours' order.
func Merge(base, ours, theirs []byte, opt MergeOptions) (MergeResult, error) {
	var res MergeResult
	schema := 0
	if opt.Key != "" {
		schema = KeyedSchema
	}
	b, err := decode("base", base, schema)
	if err != nil {
		return res, err
	}
	o, err := decode("ours", ours, schema)
	if err != nil {
		return res, err
	}
	t, err := decode("theirs", theirs, schema)
	if err != nil {
		return res, err
	}
	key := opt.Key
	for _, f := range []*File{o, t} {
		if key == "" && f.Epic.Schema == KeyedSchema {
			key = Prefix(f.Epic.ID)
		}
	}
	baseItems, ourItems, theirItems := b.Records(), o.Records(), t.Records()
	bm, om, tm := byID(baseItems), byID(ourItems), byID(theirItems)

	var mainline map[string]Item
	if len(opt.Mainline) > 0 {
		if m, err := Decode("mainline", opt.Mainline); err == nil {
			mainline = byID(m.Records())
		}
	}
	taken := map[string]bool{}
	for id := range opt.Reserved {
		taken[id] = true
	}
	for _, m := range []map[string]Item{bm, om, tm} {
		for id := range m {
			taken[id] = true
		}
	}
	// free is an id for work both sides gave the id id.
	var nextKeyed func() string
	if key != "" {
		nextKeyed = freeKeyed(key, taken, o, t)
	}
	free := func(id string) (string, error) {
		if nextKeyed != nil {
			return nextKeyed(), nil
		}
		return nextFree(id, taken)
	}
	renameOurs, renameTheirs := map[string]string{}, map[string]string{}
	for _, it := range theirItems {
		oi, inOurs := om[it.ID]
		if _, inBase := bm[it.ID]; inBase || !inOurs || same(oi, it) || it.Type == TypeEpic {
			continue
		}
		if movedHere(oi, o.Epic.ID) && movedHere(it, o.Epic.ID) {
			continue
		}
		next, err := free(it.ID)
		if err != nil {
			return res, err
		}
		taken[next] = true
		side, which := renameTheirs, "theirs"
		if pub, ok := mainline[it.ID]; ok && same(pub, it) && !same(pub, oi) {
			side, which = renameOurs, "ours"
		}
		side[it.ID] = next
		if res.Renamed == nil {
			res.Renamed = map[string]string{}
		}
		res.Renamed[it.ID] = next
		res.Conflicts = append(res.Conflicts, fmt.Sprintf("%s was added on both sides; %s is now %s. Check references to it in other files and in commit messages", it.ID, which, next))
	}
	slices.Sort(res.Conflicts)
	if len(renameOurs) > 0 {
		for i := range ourItems {
			ourItems[i] = renameRefs(ourItems[i], renameOurs)
		}
		om = byID(ourItems)
	}
	if len(renameTheirs) > 0 {
		for i := range theirItems {
			theirItems[i] = renameRefs(theirItems[i], renameTheirs)
		}
		tm = byID(theirItems)
	}

	today := opt.Today
	if today == "" {
		today = time.Now().Format("2006-01-02")
	}
	note := func(it *Item, body string) {
		it.Comments = append(it.Comments, Comment{Date: today, Author: Person{Name: mergeAuthor}, Body: body})
	}
	theirVersion := func(it Item) string {
		return "Their version of the record:\n\n```json\n" + string(encoded(it)) + "\n```"
	}
	conflict := func(format string, a ...any) { res.Conflicts = append(res.Conflicts, fmt.Sprintf(format, a...)) }
	ourMoves, theirMoves := movedOut(b.Epic, o.Epic), movedOut(b.Epic, t.Epic)
	// aside keeps a changed record whose task the other side moved away.
	aside := func(it, base Item, to, mover, changer string) Item {
		id := it.ID
		if key != "" {
			it.ID, _ = free(id)
		} else {
			it.ID = asideID(id, o.Number(), taken)
		}
		taken[it.ID] = true
		what := "came here on " + changer
		if base.ID != "" {
			what = "changed here on " + changer + " (" + strings.Join(differing(base, it), ", ") + ")"
		}
		msg := fmt.Sprintf("%s moved to %s on %s side and %s; that version is now %s. Repeat on %s what it lacks, then drop %s", id, to, mover, what, it.ID, id, it.ID)
		conflict("%s", msg)
		note(&it, "Merge conflict: "+msg+".")
		return it
	}
	var merged []Item
	for _, oi := range ourItems {
		bi, inBase := bm[oi.ID]
		ti, inTheirs := tm[oi.ID]
		to, left := theirMoves[oi.ID]
		switch {
		case !inTheirs && left && (!inBase || !same(oi, bi)):
			merged = append(merged, aside(oi, bi, to, "their", "ours"))
		case !inTheirs && !inBase:
			merged = append(merged, oi)
		case !inTheirs:
			if same(oi, bi) {
				continue
			}
			conflict("%s: deleted on their side and changed on ours; kept ours", oi.ID)
			note(&oi, "Merge conflict: deleted on their side and changed on ours; kept ours.")
			merged = append(merged, oi)
		case !inBase:
			it, differ := mergeMoved(oi, ti)
			if len(differ) > 0 {
				msg := "moved here on both sides and differs (" + strings.Join(differ, ", ") + "); kept ours"
				if key != "" && oi.Type == TypeEpic {
					msg = "both sides made an epic with this id; they are now one, with the tasks of both and the rest of ours"
				}
				conflict("%s: %s", oi.ID, msg)
				note(&it, "Merge conflict: "+msg+". "+theirVersion(ti))
			}
			merged = append(merged, it)
		default:
			it, cs := mergeItem(bi, oi, ti)
			for _, c := range cs {
				conflict("%s: %s", oi.ID, c)
			}
			if len(cs) > 0 {
				note(&it, "Merge conflict: "+strings.Join(cs, "; ")+". "+theirVersion(ti))
			}
			merged = append(merged, it)
		}
	}
	for _, ti := range theirItems {
		if _, inOurs := om[ti.ID]; inOurs {
			continue
		}
		bi, inBase := bm[ti.ID]
		if to, left := ourMoves[ti.ID]; left && (!inBase || !same(ti, bi)) {
			merged = append(merged, aside(ti, bi, to, "our", "theirs"))
			continue
		}
		if !inBase {
			merged = append(merged, ti)
			continue
		}
		if same(ti, bi) {
			continue
		}
		conflict("%s: deleted on our side and changed on theirs; kept theirs", ti.ID)
		note(&ti, "Merge conflict: deleted on our side and changed on theirs; kept theirs.")
		merged = append(merged, ti)
	}
	for _, bi := range b.Items {
		ours, theirs := ourMoves[bi.ID], theirMoves[bi.ID]
		_, inOurs := om[bi.ID]
		_, inTheirs := tm[bi.ID]
		switch {
		case inOurs || inTheirs:
		case ours != "" && theirs != "" && ours != theirs:
			conflict("%s moved to %s on our side and to %s on theirs, so both files hold it; delete its line from one of them", bi.ID, ours, theirs)
		case ours != "" && t.Epic.Archived != "", theirs != "" && o.Epic.Archived != "":
			conflict("%s moved to %s on one side and was archived with %s on the other, so it counts twice; check which is right", bi.ID, ours+theirs, o.Epic.ID)
		}
	}
	if !inOrder(merged, bm, om, tm, b.Items, o.Items, t.Items) {
		conflict("the items were sorted on both sides; kept the order of ours")
	}
	for i := range merged {
		for old, next := range res.Renamed {
			if merged[i].ID == next {
				note(&merged[i], "Renumbered from "+old+" at a merge: both sides had added "+old+" for different work.")
			}
		}
	}

	out := &File{}
	for i, it := range merged {
		if it.Type == TypeEpic {
			out.Epic = it
			out.Items = slices.Concat(merged[:i], merged[i+1:])
			break
		}
	}
	if !out.IsEpic() {
		if o.IsEpic() || t.IsEpic() {
			return res, fmt.Errorf("the merged file has no epic record")
		}
		out.Items = merged
	}
	if out.Epic.Archived != "" && len(out.Items) > 0 {
		conflict("%s was archived on one side and still has items from the other (%s first); move them to an open epic", out.Epic.ID, out.Items[0].ID)
	}
	res.Data, err = Encode(out)
	return res, err
}

// inOrder sorts what all three versions have as theirs does, when only theirs
// sorted it; the rest stays where it is. It reports false when both did, each
// in another way.
func inOrder(merged []Item, bm, om, tm map[string]Item, base, ours, theirs []Item) bool {
	common := func(items []Item) (ids []string) {
		for _, it := range items {
			_, inBase := bm[it.ID]
			_, inOurs := om[it.ID]
			_, inTheirs := tm[it.ID]
			if inBase && inOurs && inTheirs {
				ids = append(ids, it.ID)
			}
		}
		return ids
	}
	b, o, t := common(base), common(ours), common(theirs)
	if slices.Equal(t, b) || slices.Equal(t, o) {
		return true
	}
	if !slices.Equal(o, b) {
		return false
	}
	have, next := byID(merged), 0
	for i, it := range merged {
		if slices.Contains(o, it.ID) {
			merged[i] = have[t[next]]
			next++
		}
	}
	return true
}

// movedOut is where the tasks a side moved out of the epic since base went.
func movedOut(base, side Item) map[string]string {
	known := map[Comment]int{}
	for _, c := range base.Comments {
		known[c]++
	}
	out := map[string]string{}
	for _, c := range side.Comments {
		if known[c] > 0 {
			known[c]--
			continue
		}
		re := movedOutNote
		if side.Schema == KeyedSchema {
			re = keyedOutNote
		}
		if m := re.FindStringSubmatch(c.Body); m != nil {
			out[m[1]] = m[2]
		}
	}
	return out
}

// movedHere reports whether a task came to an epic from another.
func movedHere(it Item, epic string) bool {
	re := movedInNote
	if _, _, ok := Keyed(epic); ok {
		re = keyedInNote
	}
	return slices.ContainsFunc(it.Comments, func(c Comment) bool {
		m := re.FindStringSubmatch(c.Body)
		return m != nil && m[1] == epic
	})
}

// asideID is a free id under a task's own number. It counts from the epic's
// number, because two files of one merge cannot see what the other takes.
func asideID(id string, epic int, taken map[string]bool) string {
	whole, _, _ := strings.Cut(id, ".")
	for n := epic + 1; ; n += 1000 {
		if next := fmt.Sprintf("%s.%d", whole, n); !taken[next] {
			return next
		}
	}
}

// mergeMoved merges a task both sides moved here. The record it began as is
// in another file, so nothing says which side changed what: comments from
// both are kept, and any other difference is returned as a conflict.
func mergeMoved(o, t Item) (Item, []string) {
	both := mergeList(nil, fieldsOf(o)["comments"], fieldsOf(t)["comments"])
	o.Comments = nil
	_ = json.Unmarshal(both, &o.Comments)
	return o, slices.DeleteFunc(differing(o, t), func(k string) bool { return k == "comments" })
}

// differing names the keys two versions of a record differ in.
func differing(a, b Item) []string {
	am, bm := fieldsOf(a), fieldsOf(b)
	var keys []string
	for k := range am {
		if _, ok := bm[k]; !ok {
			keys = append(keys, k)
		}
	}
	for k, v := range bm {
		if !bytes.Equal(v, am[k]) {
			keys = append(keys, k)
		}
	}
	slices.Sort(keys)
	return slices.DeleteFunc(keys, func(k string) bool { return k == "id" })
}

func byID(items []Item) map[string]Item {
	m := make(map[string]Item, len(items))
	for _, it := range items {
		m[it.ID] = it
	}
	return m
}

func encoded(it Item) []byte {
	raw, _ := json.Marshal(canonical(it))
	return raw
}

func same(a, b Item) bool { return bytes.Equal(encoded(a), encoded(b)) }

// closeKeys change together: status decides whether the other three may be
// set at all.
var closeKeys = []string{"status", "done", "closed_at", "closed_by"}

var listKeys = []string{"depends", "closes", "notes", "labels", "comments"}

func mergeItem(b, o, t Item) (Item, []string) {
	if same(o, b) {
		return t, nil
	}
	if same(t, b) || same(o, t) {
		return o, nil
	}
	bm, om, tm := fieldsOf(b), fieldsOf(o), fieldsOf(t)
	out := map[string]json.RawMessage{}
	var conflicts []string

	if pick, ok := merge3(group(bm, closeKeys), group(om, closeKeys), group(tm, closeKeys)); ok && pick == 't' {
		copyKeys(out, tm, closeKeys)
	} else {
		copyKeys(out, om, closeKeys)
		if !ok {
			conflicts = append(conflicts, fmt.Sprintf("status or its stamps changed on both sides (ours %s %s, theirs %s %s); kept ours", o.Status, o.Done, t.Status, t.Done))
		}
	}
	keys := map[string]bool{}
	for _, m := range []map[string]json.RawMessage{bm, om, tm} {
		for k := range m {
			keys[k] = true
		}
	}
	sorted := make([]string, 0, len(keys))
	for k := range keys {
		sorted = append(sorted, k)
	}
	slices.Sort(sorted)
	for _, k := range sorted {
		switch {
		case slices.Contains(closeKeys, k):
		case slices.Contains(listKeys, k):
			setRaw(out, k, mergeList(bm[k], om[k], tm[k]))
		case k == "fields":
			v, cs := mergeFields(bm[k], om[k], tm[k])
			setRaw(out, k, v)
			conflicts = append(conflicts, cs...)
		default:
			pick, ok := merge3(bm[k], om[k], tm[k])
			if !ok {
				conflicts = append(conflicts, fmt.Sprintf("%s changed on both sides; kept ours", k))
			}
			if pick == 't' {
				setRaw(out, k, tm[k])
			} else {
				setRaw(out, k, om[k])
			}
		}
	}
	raw, _ := json.Marshal(out)
	var it Item
	if err := decodeStrict(raw, &it); err != nil {
		return o, append(conflicts, "merged record did not decode ("+err.Error()+"); kept ours")
	}
	if err := it.Validate(); err != nil {
		return o, append(conflicts, "merged record is invalid ("+err.Error()+"); kept ours")
	}
	return it, conflicts
}

func fieldsOf(it Item) map[string]json.RawMessage {
	m := map[string]json.RawMessage{}
	_ = json.Unmarshal(encoded(it), &m)
	return m
}

func group(m map[string]json.RawMessage, keys []string) json.RawMessage {
	parts := make([]string, len(keys))
	for i, k := range keys {
		parts[i] = string(m[k])
	}
	return json.RawMessage(strings.Join(parts, "\x00"))
}

func copyKeys(dst, src map[string]json.RawMessage, keys []string) {
	for _, k := range keys {
		setRaw(dst, k, src[k])
	}
}

func setRaw(m map[string]json.RawMessage, k string, v json.RawMessage) {
	if v == nil {
		return
	}
	m[k] = v
}

// merge3 picks the side to keep: 'o' when theirs made no change or both
// made the same one, 't' when only theirs changed, and ok=false when both
// changed differently.
func merge3(b, o, t json.RawMessage) (byte, bool) {
	switch {
	case bytes.Equal(o, b):
		return 't', true
	case bytes.Equal(t, b), bytes.Equal(o, t):
		return 'o', true
	default:
		return 'o', false
	}
}

// mergeList keeps ours' order, drops what theirs removed, and appends what
// theirs added. Entries compare by their encoded value.
func mergeList(b, o, t json.RawMessage) json.RawMessage {
	var bl, ol, tl []json.RawMessage
	_ = json.Unmarshal(b, &bl)
	_ = json.Unmarshal(o, &ol)
	_ = json.Unmarshal(t, &tl)
	has := func(l []json.RawMessage, v json.RawMessage) bool {
		return slices.ContainsFunc(l, func(x json.RawMessage) bool { return bytes.Equal(x, v) })
	}
	var out []json.RawMessage
	for _, v := range ol {
		if has(bl, v) && !has(tl, v) {
			continue
		}
		out = append(out, v)
	}
	for _, v := range tl {
		if !has(bl, v) && !has(out, v) {
			out = append(out, v)
		}
	}
	if len(out) == 0 {
		return nil
	}
	raw, _ := json.Marshal(out)
	return raw
}

func mergeFields(b, o, t json.RawMessage) (json.RawMessage, []string) {
	var bm, om, tm map[string]json.RawMessage
	_ = json.Unmarshal(b, &bm)
	_ = json.Unmarshal(o, &om)
	_ = json.Unmarshal(t, &tm)
	keys := map[string]bool{}
	for _, m := range []map[string]json.RawMessage{bm, om, tm} {
		for k := range m {
			keys[k] = true
		}
	}
	out := map[string]json.RawMessage{}
	var conflicts []string
	for k := range keys {
		pick, ok := merge3(bm[k], om[k], tm[k])
		if !ok {
			conflicts = append(conflicts, fmt.Sprintf("field %s changed on both sides; kept ours", k))
		}
		if pick == 't' {
			setRaw(out, k, tm[k])
		} else {
			setRaw(out, k, om[k])
		}
	}
	slices.Sort(conflicts)
	if len(out) == 0 {
		return nil, conflicts
	}
	raw, _ := json.Marshal(out)
	return raw, conflicts
}

var seriesNumber = regexp.MustCompile(`^([A-Za-z]+)-([0-9]{3})(\.[0-9]+)?$`)

// nextFree returns one past the highest number taken in id's series, or for
// a slug the first of slug-2, slug-3, ... not taken.
func nextFree(id string, taken map[string]bool) (string, error) {
	m := seriesNumber.FindStringSubmatch(id)
	if m == nil {
		if !slugID.MatchString(id) {
			return "", fmt.Errorf("%s was added on both sides and is neither numbered nor a slug", id)
		}
		for n := 2; ; n++ {
			if next := fmt.Sprintf("%s-%d", id, n); !taken[next] {
				return next, nil
			}
		}
	}
	highest := 0
	for t := range taken {
		if tm := seriesNumber.FindStringSubmatch(t); tm != nil && strings.EqualFold(tm[1], m[1]) {
			if n, _ := strconv.Atoi(tm[2]); n > highest {
				highest = n
			}
		}
	}
	return fmt.Sprintf("%s-%03d", m[1], highest+1), nil
}

// freeKeyed gives out free ids in a tracker of format 2. Every file of it
// takes from one counter, and a merge runs file by file, blind to what it
// gave out in the others. So each file takes numbers no other one can: past
// the highest, at a distance that is the epic's own number. An archived id
// is in taken like any other.
func freeKeyed(key string, taken map[string]bool, ours, theirs *File) func() string {
	highest := highestKeyed(taken, key)
	step := highest + 1 + len(Types)
	at := highest + 1
	switch f := ours; {
	case f.IsEpic():
		at += len(Types) + f.Number()
	case theirs.IsEpic():
		at += len(Types) + theirs.Number()
	default: // a collection holds one type
		for _, it := range slices.Concat(ours.Items, theirs.Items) {
			at += slices.Index(Types, it.Type)
			break
		}
	}
	return func() string {
		id := fmt.Sprintf("%s-%d", key, at)
		at += step
		return id
	}
}

func renameRefs(it Item, renamed map[string]string) Item {
	if next, ok := renamed[it.ID]; ok {
		it.ID = next
	}
	res := make(map[string]*regexp.Regexp, len(renamed))
	for old := range renamed {
		res[old] = regexp.MustCompile(`\b` + regexp.QuoteMeta(old) + `\b`)
	}
	for _, refs := range [][]string{it.Depends, it.Closes, it.Notes} {
		for i := range refs {
			for old, next := range renamed {
				refs[i] = res[old].ReplaceAllString(refs[i], next)
			}
		}
	}
	return it
}
