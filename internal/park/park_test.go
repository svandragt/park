package park_test

import (
	"errors"
	"slices"
	"testing"
	"time"

	_ "modernc.org/sqlite"

	"github.com/svandragt/park/internal/db"
	"github.com/svandragt/park/internal/park"
	"github.com/svandragt/park/internal/synclog"
)

var errSinkBroken = errors.New("sink broken")

type fakeSink struct {
	events []synclog.Event
	err    error
}

func (f *fakeSink) Emit(ev synclog.Event) error {
	f.events = append(f.events, ev)
	return f.err
}

func newTestStore(t *testing.T) *park.Store {
	t.Helper()
	conn, err := db.Open(":memory:")
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() { conn.Close() })
	return park.New(conn)
}

func TestPrune_DeletesOldInactiveItems(t *testing.T) {
	s := newTestStore(t)
	id, _ := s.Add(park.Item{Name: "old resolved"})
	s.SetStatus(id, "resolved")
	s.DB().Exec(`UPDATE parks SET updated_at = datetime('now', '-10 days') WHERE id = ?`, id)

	keep, _ := s.Add(park.Item{Name: "recent resolved"})
	s.SetStatus(keep, "resolved")

	active, _ := s.Add(park.Item{Name: "old active"})
	s.DB().Exec(`UPDATE parks SET updated_at = datetime('now', '-10 days') WHERE id = ?`, active)

	n, err := s.Prune(time.Now().AddDate(0, 0, -7))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if n != 1 {
		t.Errorf("expected 1 pruned, got %d", n)
	}
	if _, err := s.Get(id); err != park.ErrNotFound {
		t.Errorf("old resolved item should be deleted")
	}
	if _, err := s.Get(keep); err != nil {
		t.Errorf("recent resolved item should survive")
	}
	if _, err := s.Get(active); err != nil {
		t.Errorf("active item should survive even if old")
	}
}

func TestReopen_SetsStatusActive(t *testing.T) {
	s := newTestStore(t)
	id, _ := s.Add(park.Item{Name: "to reopen"})
	s.SetStatus(id, "resolved")

	if err := s.SetStatus(id, "active"); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	item, _ := s.Get(id)
	if item.Status != "active" {
		t.Errorf("expected active, got %s", item.Status)
	}
}

func TestGetLast_Empty(t *testing.T) {
	s := newTestStore(t)
	_, err := s.GetLast()
	if err != park.ErrNotFound {
		t.Errorf("expected ErrNotFound, got %v", err)
	}
}

func TestDelete_RemovesItem(t *testing.T) {
	s := newTestStore(t)
	id, _ := s.Add(park.Item{Name: "to delete"})

	if err := s.Delete(id); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	_, err := s.Get(id)
	if err != park.ErrNotFound {
		t.Errorf("expected ErrNotFound after delete, got %v", err)
	}
}

func TestDelete_NotFound(t *testing.T) {
	s := newTestStore(t)
	if err := s.Delete(999); err != park.ErrNotFound {
		t.Errorf("expected ErrNotFound, got %v", err)
	}
}

func TestSearch_FilterByTag(t *testing.T) {
	s := newTestStore(t)
	s.Add(park.Item{Name: "tagged", Tags: "auth,urgent"})
	s.Add(park.Item{Name: "untagged"})

	results, err := s.Search("tagged", park.ListFilter{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(results) != 1 {
		t.Fatalf("expected 1 result without tag filter, got %d", len(results))
	}

	results, err = s.Search("tagged", park.ListFilter{Tag: "auth"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(results) != 1 || results[0].Name != "tagged" {
		t.Errorf("expected 1 match for tag=auth, got %d", len(results))
	}

	results, err = s.Search("tagged", park.ListFilter{Tag: "missing"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(results) != 0 {
		t.Errorf("expected 0 results for non-matching tag, got %d", len(results))
	}
}

func TestSearch_FilterByType(t *testing.T) {
	s := newTestStore(t)
	s.Add(park.Item{Name: "a bug item", Type: "bug"})
	s.Add(park.Item{Name: "a feature item", Type: "feature"})

	results, err := s.Search("item", park.ListFilter{Type: "bug"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(results) != 1 || results[0].Type != "bug" {
		t.Errorf("expected 1 bug result, got %d", len(results))
	}
}

func TestSearch_FilterByRemote(t *testing.T) {
	s := newTestStore(t)
	s.Add(park.Item{Name: "repo item", Remote: "https://github.com/org/repo"})
	s.Add(park.Item{Name: "other item", Remote: "https://github.com/org/other"})

	results, err := s.Search("item", park.ListFilter{Remote: "https://github.com/org/repo"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(results) != 1 || results[0].Remote != "https://github.com/org/repo" {
		t.Errorf("expected 1 result for remote filter, got %d", len(results))
	}
}

func TestSearch_FilterByBranch(t *testing.T) {
	s := newTestStore(t)
	s.Add(park.Item{Name: "main branch item", Branch: "main"})
	s.Add(park.Item{Name: "feat branch item", Branch: "feature/x"})

	results, err := s.Search("item", park.ListFilter{Branch: "main"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(results) != 1 || results[0].Branch != "main" {
		t.Errorf("expected 1 result for branch filter, got %d", len(results))
	}
}

func TestSearch_FindsNewlyAddedItem(t *testing.T) {
	s := newTestStore(t)
	s.Add(park.Item{Name: "widget frobnicator"})

	results, err := s.Search("frobnicator", park.ListFilter{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(results) != 1 {
		t.Fatalf("expected 1 result, got %d", len(results))
	}
}

func TestSearch_EditUpdatesIndex(t *testing.T) {
	s := newTestStore(t)
	id, _ := s.Add(park.Item{Name: "oldname"})

	newName := "renameditem"
	if err := s.Update(id, park.UpdateFields{Name: &newName}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	results, err := s.Search("renameditem", park.ListFilter{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(results) != 1 {
		t.Errorf("expected 1 result for new name, got %d", len(results))
	}

	results, err = s.Search("oldname", park.ListFilter{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(results) != 0 {
		t.Errorf("expected 0 results for old name, got %d", len(results))
	}
}

func TestSearch_DeleteRemovesFromIndex(t *testing.T) {
	s := newTestStore(t)
	id, _ := s.Add(park.Item{Name: "gonesoon"})

	if err := s.Delete(id); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	results, err := s.Search("gonesoon", park.ListFilter{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(results) != 0 {
		t.Errorf("expected 0 results after delete, got %d", len(results))
	}
}

func TestSearch_SetStatusKeepsItemFindable(t *testing.T) {
	s := newTestStore(t)
	id, _ := s.Add(park.Item{Name: "statuschangeitem"})

	if err := s.SetStatus(id, "resolved"); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	results, err := s.Search("statuschangeitem", park.ListFilter{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(results) != 1 {
		t.Errorf("expected 1 result after status change, got %d", len(results))
	}
}

func TestAdd_GeneratesUID(t *testing.T) {
	s := newTestStore(t)
	id, err := s.Add(park.Item{Name: "has uid"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	item, err := s.Get(id)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if item.UID == "" {
		t.Error("expected a generated UID, got empty string")
	}
}

func TestAdd_EmitsAddEvent(t *testing.T) {
	s := newTestStore(t)
	sink := &fakeSink{}
	s.SetSink(sink)

	id, err := s.Add(park.Item{Name: "emits", Tags: "x"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(sink.events) != 1 {
		t.Fatalf("expected 1 event, got %d", len(sink.events))
	}
	ev := sink.events[0]
	if ev.Op != "add" {
		t.Errorf("op = %q, want add", ev.Op)
	}
	item, _ := s.Get(id)
	if ev.UID != item.UID {
		t.Errorf("event uid = %q, want %q", ev.UID, item.UID)
	}
	if ev.Fields["name"] != "emits" {
		t.Errorf("expected fields to carry name, got %+v", ev.Fields)
	}
}

func TestUpdate_EmitsEditEventWithOnlyChangedFields(t *testing.T) {
	s := newTestStore(t)
	id, _ := s.Add(park.Item{Name: "orig"})
	sink := &fakeSink{}
	s.SetSink(sink)

	newName := "renamed"
	if err := s.Update(id, park.UpdateFields{Name: &newName}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(sink.events) != 1 {
		t.Fatalf("expected 1 event, got %d", len(sink.events))
	}
	ev := sink.events[0]
	if ev.Op != "edit" {
		t.Errorf("op = %q, want edit", ev.Op)
	}
	if ev.Fields["name"] != "renamed" {
		t.Errorf("expected changed name field, got %+v", ev.Fields)
	}
	if _, ok := ev.Fields["description"]; ok {
		t.Errorf("expected unchanged fields to be absent, got %+v", ev.Fields)
	}
}

func TestSetStatus_EmitsStatusEvent(t *testing.T) {
	s := newTestStore(t)
	id, _ := s.Add(park.Item{Name: "orig"})
	sink := &fakeSink{}
	s.SetSink(sink)

	if err := s.SetStatus(id, "resolved"); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(sink.events) != 1 {
		t.Fatalf("expected 1 event, got %d", len(sink.events))
	}
	ev := sink.events[0]
	if ev.Op != "status" {
		t.Errorf("op = %q, want status", ev.Op)
	}
	if ev.Fields["status"] != "resolved" {
		t.Errorf("expected status field, got %+v", ev.Fields)
	}
}

func TestDelete_EmitsDeleteEvent(t *testing.T) {
	s := newTestStore(t)
	id, _ := s.Add(park.Item{Name: "orig"})
	item, _ := s.Get(id)
	sink := &fakeSink{}
	s.SetSink(sink)

	if err := s.Delete(id); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(sink.events) != 1 {
		t.Fatalf("expected 1 event, got %d", len(sink.events))
	}
	ev := sink.events[0]
	if ev.Op != "delete" {
		t.Errorf("op = %q, want delete", ev.Op)
	}
	if ev.UID != item.UID {
		t.Errorf("event uid = %q, want %q", ev.UID, item.UID)
	}
	if ev.Fields != nil {
		t.Errorf("expected no fields on delete, got %+v", ev.Fields)
	}
}

func TestSinkError_DoesNotFailTheCommand(t *testing.T) {
	s := newTestStore(t)
	sink := &fakeSink{err: errSinkBroken}
	s.SetSink(sink)

	if _, err := s.Add(park.Item{Name: "still works"}); err != nil {
		t.Fatalf("sink error leaked into Add: %v", err)
	}
}

func TestPrune_EmitsDeleteEventPerRow(t *testing.T) {
	s := newTestStore(t)
	id, _ := s.Add(park.Item{Name: "old resolved"})
	s.SetStatus(id, "resolved")
	s.DB().Exec(`UPDATE parks SET updated_at = datetime('now', '-10 days') WHERE id = ?`, id)
	item, _ := s.Get(id)

	sink := &fakeSink{}
	s.SetSink(sink)

	n, err := s.Prune(time.Now().AddDate(0, 0, -7))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if n != 1 {
		t.Fatalf("expected 1 pruned, got %d", n)
	}
	if len(sink.events) != 1 {
		t.Fatalf("expected 1 event, got %d", len(sink.events))
	}
	if sink.events[0].Op != "delete" || sink.events[0].UID != item.UID {
		t.Errorf("unexpected event: %+v", sink.events[0])
	}
}

func TestUpdateRemote_EmitsEditEventPerRow(t *testing.T) {
	s := newTestStore(t)
	s.Add(park.Item{Name: "a", Remote: "https://old"})
	s.Add(park.Item{Name: "b", Remote: "https://old"})

	sink := &fakeSink{}
	s.SetSink(sink)

	n, err := s.UpdateRemote("https://old", "https://new")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if n != 2 {
		t.Fatalf("expected 2 updated, got %d", n)
	}
	if len(sink.events) != 2 {
		t.Fatalf("expected 2 events, got %d", len(sink.events))
	}
	for _, ev := range sink.events {
		if ev.Op != "edit" || ev.Fields["remote"] != "https://new" {
			t.Errorf("unexpected event: %+v", ev)
		}
	}
}

func TestGetLast_ReturnsMostRecent(t *testing.T) {
	s := newTestStore(t)
	s.Add(park.Item{Name: "first"})
	id, _ := s.Add(park.Item{Name: "second"})

	item, err := s.GetLast()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if item.ID != id {
		t.Errorf("got ID %d, want %d", item.ID, id)
	}
}

func TestChildren_ReturnsDirectChildrenOfAllStatuses(t *testing.T) {
	s := newTestStore(t)
	pid, _ := s.Add(park.Item{Name: "milestone"})
	parent, _ := s.Get(pid)
	s.Add(park.Item{Name: "stranger"})
	cid, _ := s.Add(park.Item{Name: "child", Parent: parent.UID})
	s.SetStatus(cid, "resolved")
	s.Add(park.Item{Name: "child 2", Parent: parent.UID})

	kids, err := s.Children(parent.UID)
	if err != nil {
		t.Fatalf("children: %v", err)
	}
	if len(kids) != 2 {
		t.Fatalf("expected 2 children, got %d", len(kids))
	}
	got, err := s.GetByUID(parent.UID)
	if err != nil || got.Name != "milestone" {
		t.Errorf("GetByUID = %+v, %v; want milestone", got, err)
	}
	if _, err := s.GetByUID("nope"); err != park.ErrNotFound {
		t.Errorf("GetByUID unknown = %v, want ErrNotFound", err)
	}
}

func TestPrune_ClearsParentOnSurvivingChildren(t *testing.T) {
	s := newTestStore(t)
	pid, _ := s.Add(park.Item{Name: "milestone"})
	parent, _ := s.Get(pid)
	cid, _ := s.Add(park.Item{Name: "child", Parent: parent.UID})
	s.SetStatus(pid, "resolved")
	sink := &fakeSink{}
	s.SetSink(sink)

	if _, err := s.Prune(time.Now().Add(time.Hour)); err != nil {
		t.Fatalf("prune: %v", err)
	}

	child, _ := s.Get(cid)
	if child.Parent != "" {
		t.Errorf("parent = %q, want cleared", child.Parent)
	}
	edits := 0
	for _, ev := range sink.events {
		if ev.Op == "edit" && ev.Fields["parent"] == "" {
			edits++
		}
	}
	if edits != 1 {
		t.Errorf("expected 1 parent-clearing edit event, got %d", edits)
	}
}

func TestRetypeAll_RewritesMatchingRowsAndEmitsEditPerItem(t *testing.T) {
	s := newTestStore(t)
	s.Add(park.Item{Name: "a", Type: "project"})
	s.Add(park.Item{Name: "b", Type: "project"})
	s.Add(park.Item{Name: "c", Type: "bug"})
	sink := &fakeSink{}
	s.SetSink(sink)

	n, err := s.RetypeAll("project", "task")
	if err != nil {
		t.Fatalf("retype: %v", err)
	}
	if n != 2 {
		t.Errorf("n = %d, want 2", n)
	}
	if len(sink.events) != 2 {
		t.Fatalf("expected 2 edit events, got %d", len(sink.events))
	}
	for _, ev := range sink.events {
		if ev.Op != "edit" || ev.Fields["type"] != "task" {
			t.Errorf("unexpected event %+v", ev)
		}
	}
	tasks, _ := s.List(park.ListFilter{Type: "task"})
	if len(tasks) != 2 {
		t.Errorf("expected 2 tasks, got %d", len(tasks))
	}
}

func TestUpdate_RemoteAndBranch(t *testing.T) {
	s := newTestStore(t)
	id, _ := s.Add(park.Item{Name: "a", Remote: "https://old", Branch: "main"})

	sink := &fakeSink{}
	s.SetSink(sink)

	r, b := "https://new", ""
	if err := s.Update(id, park.UpdateFields{Remote: &r, Branch: &b}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	got, _ := s.Get(id)
	if got.Remote != "https://new" || got.Branch != "" {
		t.Errorf("remote/branch = %q/%q", got.Remote, got.Branch)
	}
	if len(sink.events) != 1 || sink.events[0].Fields["remote"] != "https://new" || sink.events[0].Fields["branch"] != "" {
		t.Errorf("unexpected events: %+v", sink.events)
	}
	if _, ok := sink.events[0].Fields["branch"]; !ok {
		t.Error("event lacks branch field")
	}
}

func TestSearch_HyphenatedTicketKey(t *testing.T) {
	s := newTestStore(t)
	s.Add(park.Item{Name: "follow up ABC-716 email"})

	results, err := s.Search("ABC-716", park.ListFilter{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(results) != 1 {
		t.Fatalf("expected 1 result, got %d", len(results))
	}
}

func TestSearch_QuoteInKeyword(t *testing.T) {
	s := newTestStore(t)
	s.Add(park.Item{Name: `say "hello" world`})

	if _, err := s.Search(`"hello`, park.ListFilter{}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestMentions_MatchesActiveItemsOnRemoteByLiteralText(t *testing.T) {
	s := newTestStore(t)
	remote := "https://github.com/x/y"
	hit, _ := s.Add(park.Item{Name: "in body", Body: "see cmd/my_file.go for the leak", Remote: remote})
	_, _ = s.Add(park.Item{Name: "wildcard lookalike", Body: "cmd/myXfile.go", Remote: remote})
	_, _ = s.Add(park.Item{Name: "other remote", Body: "cmd/my_file.go", Remote: "https://github.com/x/z"})
	done, _ := s.Add(park.Item{Name: "resolved", Body: "cmd/my_file.go", Remote: remote})
	s.SetStatus(done, "resolved")
	pct, _ := s.Add(park.Item{Name: "100% done", Remote: remote})

	got, err := s.Mentions(remote, "cmd/my_file.go")
	if err != nil {
		t.Fatalf("Mentions: %v", err)
	}
	if len(got) != 1 || got[0].ID != hit {
		t.Errorf("got %+v, want only item %d", got, hit)
	}

	got, _ = s.Mentions(remote, "100%")
	if len(got) != 1 || got[0].ID != pct {
		t.Errorf("%% must match literally, got %+v", got)
	}
}

// _ and % in a tag are literal characters, not LIKE wildcards.
func TestTagFilter_MatchesWildcardsLiterally(t *testing.T) {
	s := newTestStore(t)
	s.Add(park.Item{Name: "underscore note", Tags: "a_b"})
	s.Add(park.Item{Name: "lookalike note", Tags: "axb"})
	s.Add(park.Item{Name: "percent note", Tags: "100%done"})

	for _, tc := range []struct{ tag, want string }{{"a_b", "underscore note"}, {"100%", ""}} {
		listed, err := s.List(park.ListFilter{Tag: tc.tag})
		if err != nil {
			t.Fatalf("list: %v", err)
		}
		searched, err := s.Search("note", park.ListFilter{Tag: tc.tag})
		if err != nil {
			t.Fatalf("search: %v", err)
		}
		for name, got := range map[string][]park.Item{"List": listed, "Search": searched} {
			var names []string
			for _, it := range got {
				names = append(names, it.Name)
			}
			if want := tc.want; (want == "" && len(names) != 0) || (want != "" && (len(names) != 1 || names[0] != want)) {
				t.Errorf("%s --tag %s = %v, want [%s]", name, tc.tag, names, want)
			}
		}
	}
}

func TestAdd_StoresDueAndReadsItBackEverywhere(t *testing.T) {
	s := newTestStore(t)
	id, err := s.Add(park.Item{Name: "dated widget", Remote: "r", Due: "2026-12-12"})
	if err != nil {
		t.Fatalf("add: %v", err)
	}
	plain, _ := s.Add(park.Item{Name: "plain widget", Remote: "r"})

	got, _ := s.Get(id)
	if got.Due != "2026-12-12" {
		t.Errorf("Get: due = %q, want 2026-12-12", got.Due)
	}
	if byUID, _ := s.GetByUID(got.UID); byUID.Due != "2026-12-12" {
		t.Errorf("GetByUID: due = %q", byUID.Due)
	}
	if p, _ := s.Get(plain); p.Due != "" {
		t.Errorf("an item without a date has due = %q", p.Due)
	}
	listed, err := s.List(park.ListFilter{Status: "active"})
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(listed, func(it park.Item) bool { return it.ID == id })
	if i < 0 {
		t.Fatalf("List omitted dated item %d", id)
	}
	if listed[i].Due != "2026-12-12" {
		t.Errorf("List: due = %q", listed[i].Due)
	}
	found, _ := s.Search("dated", park.ListFilter{})
	if len(found) != 1 || found[0].Due != "2026-12-12" {
		t.Errorf("Search: %+v", found)
	}
	mentioned, _ := s.Mentions("r", "dated")
	if len(mentioned) != 1 || mentioned[0].Due != "2026-12-12" {
		t.Errorf("Mentions: %+v", mentioned)
	}
}

func TestAdd_EventCarriesDue(t *testing.T) {
	s := newTestStore(t)
	sink := &fakeSink{}
	s.SetSink(sink)

	s.Add(park.Item{Name: "dated", Due: "2026-12-12"})

	if got := sink.events[0].Fields["due"]; got != "2026-12-12" {
		t.Errorf("add event due = %v, want 2026-12-12; fields %+v", got, sink.events[0].Fields)
	}
}

func TestUpdate_SetsAndClearsDueAndEmitsIt(t *testing.T) {
	s := newTestStore(t)
	id, _ := s.Add(park.Item{Name: "x"})
	sink := &fakeSink{}
	s.SetSink(sink)

	set := "2026-12-12"
	if err := s.Update(id, park.UpdateFields{Due: &set}); err != nil {
		t.Fatalf("set: %v", err)
	}
	if got, _ := s.Get(id); got.Due != set {
		t.Errorf("due after set = %q, want %q", got.Due, set)
	}
	if got := sink.events[0].Fields["due"]; got != set {
		t.Errorf("edit event due = %v, want %q", got, set)
	}

	empty := ""
	if err := s.Update(id, park.UpdateFields{Due: &empty}); err != nil {
		t.Fatalf("clear: %v", err)
	}
	if got, _ := s.Get(id); got.Due != "" {
		t.Errorf("due after clear = %q, want empty", got.Due)
	}
	if got, ok := sink.events[1].Fields["due"]; !ok || got != "" {
		t.Errorf("clearing must emit due as an empty string, got %v (present %v)", got, ok)
	}
}

func TestUpdate_ClaimIsStoredReadBackAndEmitted(t *testing.T) {
	s := newTestStore(t)
	id, _ := s.Add(park.Item{Name: "x", Remote: "r"})
	sink := &fakeSink{}
	s.SetSink(sink)

	link := "https://github.com/o/r/pull/727"
	if err := s.Update(id, park.UpdateFields{Claim: &link}); err != nil {
		t.Fatalf("claim: %v", err)
	}
	got, _ := s.Get(id)
	if got.Claim != link {
		t.Errorf("Get: claim = %q, want %q", got.Claim, link)
	}
	if byUID, _ := s.GetByUID(got.UID); byUID.Claim != link {
		t.Errorf("GetByUID: claim = %q", byUID.Claim)
	}
	if listed, _ := s.List(park.ListFilter{Status: "active"}); len(listed) != 1 || listed[0].Claim != link {
		t.Errorf("List: %+v", listed)
	}
	if found, _ := s.Search("x", park.ListFilter{Status: "active"}); len(found) != 1 || found[0].Claim != link {
		t.Errorf("Search: %+v", found)
	}
	if ev := sink.events[0]; ev.Op != "edit" || ev.Fields["claim"] != link {
		t.Errorf("edit event = %+v, want claim %q", ev, link)
	}
}

func TestAdd_EventCarriesEmptyClaim(t *testing.T) {
	s := newTestStore(t)
	sink := &fakeSink{}
	s.SetSink(sink)

	s.Add(park.Item{Name: "x"})

	if got, ok := sink.events[0].Fields["claim"]; !ok || got != "" {
		t.Errorf("add event claim = %v (present %v), want an empty string", got, ok)
	}
}

func TestSetStatus_ClearsClaimWhenClosedAndEmitsIt(t *testing.T) {
	for _, status := range []string{"resolved", "archived"} {
		t.Run(status, func(t *testing.T) {
			s := newTestStore(t)
			link := "https://github.com/o/r/pull/727"
			id, _ := s.Add(park.Item{Name: "x"})
			s.Update(id, park.UpdateFields{Claim: &link})
			sink := &fakeSink{}
			s.SetSink(sink)

			if err := s.SetStatus(id, status); err != nil {
				t.Fatalf("SetStatus: %v", err)
			}
			if got, _ := s.Get(id); got.Claim != "" {
				t.Errorf("claim after %s = %q, want empty", status, got.Claim)
			}
			if got, ok := sink.events[0].Fields["claim"]; !ok || got != "" {
				t.Errorf("status event claim = %v (present %v), want an empty string", got, ok)
			}
		})
	}
}

func TestSetStatus_ActiveLeavesClaimAlone(t *testing.T) {
	s := newTestStore(t)
	link := "a thread"
	id, _ := s.Add(park.Item{Name: "x"})
	s.Update(id, park.UpdateFields{Claim: &link})
	sink := &fakeSink{}
	s.SetSink(sink)

	s.SetStatus(id, "active")

	if got, _ := s.Get(id); got.Claim != link {
		t.Errorf("claim = %q, want %q", got.Claim, link)
	}
	if _, ok := sink.events[0].Fields["claim"]; ok {
		t.Errorf("an active status event carries claim: %+v", sink.events[0].Fields)
	}
}

// Due returns active items whose date is today or earlier, on the given
// remote or with no remote, and nothing else.
func TestDue_ActiveItemsDueTodayOrEarlierOnRemoteOrNone(t *testing.T) {
	s := newTestStore(t)
	add := func(name, remote, due string) int64 {
		id, err := s.Add(park.Item{Name: name, Remote: remote, Due: due})
		if err != nil {
			t.Fatalf("add %s: %v", name, err)
		}
		return id
	}
	add("overdue-here", "r1", "2026-11-01")
	add("today-anywhere", "", "2026-11-30")
	add("overdue-elsewhere", "r2", "2026-11-01")
	add("future", "r1", "2026-12-01")
	add("undated", "r1", "")
	done := add("overdue-resolved", "r1", "2026-10-01")
	s.SetStatus(done, "resolved")

	got, err := s.Due("2026-11-30", "r1")
	if err != nil {
		t.Fatalf("due: %v", err)
	}
	var names []string
	for _, it := range got {
		names = append(names, it.Name)
	}
	if len(names) != 2 || names[0] != "overdue-here" || names[1] != "today-anywhere" {
		t.Errorf("Due = %q, want [overdue-here today-anywhere] (most overdue first)", names)
	}
}

func TestClaim_SecondClaimIsRefusedAndEmitsNothing(t *testing.T) {
	s := newTestStore(t)
	id, _ := s.Add(park.Item{Name: "x"})
	sink := &fakeSink{}
	s.SetSink(sink)

	if err := s.Claim(id, "first"); err != nil {
		t.Fatalf("first claim: %v", err)
	}
	if len(sink.events) != 1 || sink.events[0].Op != "edit" || sink.events[0].Fields["claim"] != "first" {
		t.Fatalf("events after first claim = %+v, want one edit carrying the claim", sink.events)
	}

	var held *park.ClaimedError
	if err := s.Claim(id, "second"); !errors.As(err, &held) || held.Holder != "first" {
		t.Errorf("second claim error = %v, want ClaimedError naming first", err)
	}
	if got, _ := s.Get(id); got.Claim != "first" {
		t.Errorf("claim = %q, want first", got.Claim)
	}
	if err := s.Claim(id, "first"); err != nil {
		t.Errorf("same-link claim: %v, want a no-op success", err)
	}
	if len(sink.events) != 1 {
		t.Errorf("refused and repeated claims emitted %d event(s), want 1 in total", len(sink.events))
	}
}

func TestClaim_RefusesMissingAndNonActiveItems(t *testing.T) {
	s := newTestStore(t)
	id, _ := s.Add(park.Item{Name: "x"})
	s.SetStatus(id, "resolved")

	var inactive *park.NotActiveError
	if err := s.Claim(id, "a"); !errors.As(err, &inactive) || inactive.Status != "resolved" {
		t.Errorf("claim on a resolved item = %v, want NotActiveError for resolved", err)
	}
	if err := s.Claim(999, "a"); err != park.ErrNotFound {
		t.Errorf("claim on an unknown id = %v, want ErrNotFound", err)
	}
}

func TestUpdate_ClaimOnAResolvedItemWritesNothing(t *testing.T) {
	s := newTestStore(t)
	id, _ := s.Add(park.Item{Name: "x"})
	s.SetStatus(id, "resolved")
	sink := &fakeSink{}
	s.SetSink(sink)

	name, claim := "renamed", "a thread"
	var inactive *park.NotActiveError
	if err := s.Update(id, park.UpdateFields{Name: &name, Claim: &claim}); !errors.As(err, &inactive) || inactive.Status != "resolved" {
		t.Errorf("name + claim on a resolved item = %v, want NotActiveError for resolved", err)
	}
	if err := s.Update(id, park.UpdateFields{Claim: &claim}); !errors.As(err, &inactive) {
		t.Errorf("claim-only on a resolved item = %v, want NotActiveError", err)
	}
	if err := s.Update(999, park.UpdateFields{Claim: &claim}); err != park.ErrNotFound {
		t.Errorf("claim on an unknown id = %v, want ErrNotFound", err)
	}
	if got, _ := s.Get(id); got.Name != "x" || got.Claim != "" {
		t.Errorf("name = %q, claim = %q, want x and empty", got.Name, got.Claim)
	}
	if len(sink.events) != 0 {
		t.Errorf("refused updates emitted %d event(s), want 0", len(sink.events))
	}
}
