package park_test

import (
	"testing"
	"time"

	"github.com/svandragt/park/internal/park"
	"github.com/svandragt/park/internal/synclog"
)

func TestFold_AppliesAddEditStatusDelete(t *testing.T) {
	s := newTestStore(t)
	dir := t.TempDir()

	uid := synclog.NewULID()
	events := []synclog.Event{
		{UID: uid, Op: "add", TS: "2026-01-01T00:00:00Z", Device: "host1", Fields: map[string]any{
			"name": "original", "status": "active",
		}},
		{UID: uid, Op: "edit", TS: "2026-01-01T00:00:01Z", Device: "host1", Fields: map[string]any{
			"name": "renamed",
		}},
		{UID: uid, Op: "status", TS: "2026-01-01T00:00:02Z", Device: "host1", Fields: map[string]any{
			"status": "resolved",
		}},
	}
	for _, ev := range events {
		if err := synclog.Append(dir, "host1", ev); err != nil {
			t.Fatalf("append: %v", err)
		}
	}

	applied, err := s.Fold(dir)
	if err != nil {
		t.Fatalf("fold: %v", err)
	}
	if applied != 3 {
		t.Fatalf("applied = %d, want 3", applied)
	}

	items, err := s.List(park.ListFilter{Status: "resolved"})
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(items) != 1 {
		t.Fatalf("expected 1 resolved item, got %d", len(items))
	}
	if items[0].Name != "renamed" {
		t.Errorf("name = %q, want renamed", items[0].Name)
	}
	if items[0].UID != uid {
		t.Errorf("uid = %q, want %q", items[0].UID, uid)
	}
}

func TestFold_AddIsIdempotent(t *testing.T) {
	s := newTestStore(t)
	dir := t.TempDir()
	uid := synclog.NewULID()
	ev := synclog.Event{UID: uid, Op: "add", TS: "2026-01-01T00:00:00Z", Device: "host1", Fields: map[string]any{"name": "a"}}
	if err := synclog.Append(dir, "host1", ev); err != nil {
		t.Fatalf("append: %v", err)
	}

	if _, err := s.Fold(dir); err != nil {
		t.Fatalf("first fold: %v", err)
	}
	if _, err := s.Fold(dir); err != nil {
		t.Fatalf("second fold: %v", err)
	}

	items, err := s.List(park.ListFilter{})
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(items) != 1 {
		t.Fatalf("expected 1 item after re-folding, got %d", len(items))
	}
}

func TestFold_DeleteRemovesRow(t *testing.T) {
	s := newTestStore(t)
	dir := t.TempDir()
	uid := synclog.NewULID()
	if err := synclog.Append(dir, "host1", synclog.Event{UID: uid, Op: "add", TS: "2026-01-01T00:00:00Z", Fields: map[string]any{"name": "a"}}); err != nil {
		t.Fatalf("append add: %v", err)
	}
	if err := synclog.Append(dir, "host1", synclog.Event{UID: uid, Op: "delete", TS: "2026-01-01T00:00:01Z"}); err != nil {
		t.Fatalf("append delete: %v", err)
	}

	if _, err := s.Fold(dir); err != nil {
		t.Fatalf("fold: %v", err)
	}

	items, err := s.List(park.ListFilter{})
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(items) != 0 {
		t.Fatalf("expected item deleted, got %d items", len(items))
	}
}

// An edit/status/delete for a uid whose "add" hasn't arrived yet is dropped
// silently rather than queued, a documented ceiling.
func TestFold_SkipsEventsForUnknownUID(t *testing.T) {
	s := newTestStore(t)
	dir := t.TempDir()
	if err := synclog.Append(dir, "host1", synclog.Event{UID: "unknown", Op: "status", TS: "2026-01-01T00:00:00Z", Fields: map[string]any{"status": "resolved"}}); err != nil {
		t.Fatalf("append: %v", err)
	}

	applied, err := s.Fold(dir)
	if err != nil {
		t.Fatalf("fold: %v", err)
	}
	if applied != 0 {
		t.Fatalf("applied = %d, want 0", applied)
	}
}

// Cross-machine ordering: an "edit" from host2 that came after host1's "add"
// in time must apply even though host2's file is folded independently.
func TestFold_OrdersEventsAcrossFilesByTimestamp(t *testing.T) {
	s := newTestStore(t)
	dir := t.TempDir()
	uid := synclog.NewULID()
	if err := synclog.Append(dir, "host1", synclog.Event{UID: uid, Op: "add", TS: "2026-01-01T00:00:00Z", Fields: map[string]any{"name": "a"}}); err != nil {
		t.Fatalf("append add: %v", err)
	}
	if err := synclog.Append(dir, "host2", synclog.Event{UID: uid, Op: "edit", TS: "2026-01-01T00:00:01Z", Fields: map[string]any{"name": "b"}}); err != nil {
		t.Fatalf("append edit: %v", err)
	}

	if _, err := s.Fold(dir); err != nil {
		t.Fatalf("fold: %v", err)
	}

	item, err := s.Get(1)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if item.Name != "b" {
		t.Errorf("name = %q, want b (edit should apply after add)", item.Name)
	}
}

// The fold must not re-emit what it reads: applying events via the emitting
// paths would make the log grow without bound on every fold.
func TestFold_EmitsNothing(t *testing.T) {
	s := newTestStore(t)
	dir := t.TempDir()
	uid1, uid2 := synclog.NewULID(), synclog.NewULID()
	events := []synclog.Event{
		{UID: uid1, Op: "add", TS: "2026-01-01T00:00:00Z", Fields: map[string]any{"name": "a"}},
		{UID: uid2, Op: "add", TS: "2026-01-01T00:00:01Z", Fields: map[string]any{"name": "b"}},
		{UID: uid1, Op: "status", TS: "2026-01-01T00:00:02Z", Fields: map[string]any{"status": "resolved"}},
	}
	for _, ev := range events {
		if err := synclog.Append(dir, "host1", ev); err != nil {
			t.Fatalf("append: %v", err)
		}
	}

	sink := &fakeSink{}
	s.SetSink(sink)

	if _, err := s.Fold(dir); err != nil {
		t.Fatalf("fold: %v", err)
	}

	if len(sink.events) != 0 {
		t.Fatalf("expected fold to emit nothing, sink saw %d events: %+v", len(sink.events), sink.events)
	}
}

func TestFold_PersistsOffsetsSoRefoldIsIncremental(t *testing.T) {
	s := newTestStore(t)
	dir := t.TempDir()
	uid := synclog.NewULID()
	if err := synclog.Append(dir, "host1", synclog.Event{UID: uid, Op: "add", TS: "2026-01-01T00:00:00Z", Fields: map[string]any{"name": "a"}}); err != nil {
		t.Fatalf("append: %v", err)
	}

	applied, err := s.Fold(dir)
	if err != nil {
		t.Fatalf("first fold: %v", err)
	}
	if applied != 1 {
		t.Fatalf("applied = %d, want 1", applied)
	}

	applied, err = s.Fold(dir)
	if err != nil {
		t.Fatalf("second fold: %v", err)
	}
	if applied != 0 {
		t.Fatalf("second fold applied = %d, want 0 (offset should have advanced)", applied)
	}
}

func TestFold_AppliesDueFromAddAndEdit(t *testing.T) {
	s := newTestStore(t)
	dir := t.TempDir()
	uid := synclog.NewULID()
	for _, ev := range []synclog.Event{
		{UID: uid, Op: "add", TS: "2026-01-01T00:00:00Z", Device: "host1", Fields: map[string]any{"name": "a", "due": "2026-12-12"}},
		{UID: uid, Op: "edit", TS: "2026-01-01T00:00:01Z", Device: "host1", Fields: map[string]any{"due": "2027-01-15"}},
	} {
		if err := synclog.Append(dir, "host1", ev); err != nil {
			t.Fatalf("append: %v", err)
		}
	}

	if _, err := s.Fold(dir); err != nil {
		t.Fatalf("fold: %v", err)
	}
	it, err := s.GetByUID(uid)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if it.Due != "2027-01-15" {
		t.Errorf("due = %q, want the edit's 2027-01-15", it.Due)
	}

	// An edit with an empty due clears it.
	if err := synclog.Append(dir, "host1", synclog.Event{UID: uid, Op: "edit", TS: "2026-01-01T00:00:02Z", Fields: map[string]any{"due": ""}}); err != nil {
		t.Fatalf("append: %v", err)
	}
	if _, err := s.Fold(dir); err != nil {
		t.Fatalf("fold: %v", err)
	}
	if it, _ := s.GetByUID(uid); it.Due != "" {
		t.Errorf("due after clearing edit = %q", it.Due)
	}
}

func TestFold_AddWithDueOnFreshStore(t *testing.T) {
	s := newTestStore(t)
	dir := t.TempDir()
	uid := synclog.NewULID()
	if err := synclog.Append(dir, "host1", synclog.Event{UID: uid, Op: "add", TS: "2026-01-01T00:00:00Z", Fields: map[string]any{"name": "a", "due": "2026-12-12"}}); err != nil {
		t.Fatalf("append: %v", err)
	}
	if _, err := s.Fold(dir); err != nil {
		t.Fatalf("fold: %v", err)
	}
	if it, _ := s.GetByUID(uid); it == nil || it.Due != "2026-12-12" {
		t.Errorf("due = %+v, want 2026-12-12", it)
	}
}

func TestFold_AppliesClaimFromAddEditAndStatus(t *testing.T) {
	s := newTestStore(t)
	dir := t.TempDir()
	uid := synclog.NewULID()
	appendEv := func(ev synclog.Event) {
		t.Helper()
		if err := synclog.Append(dir, "host1", ev); err != nil {
			t.Fatalf("append: %v", err)
		}
		if _, err := s.Fold(dir); err != nil {
			t.Fatalf("fold: %v", err)
		}
	}
	claimOf := func() string {
		t.Helper()
		it, err := s.GetByUID(uid)
		if err != nil {
			t.Fatalf("get: %v", err)
		}
		return it.Claim
	}

	appendEv(synclog.Event{UID: uid, Op: "add", TS: "2026-01-01T00:00:00Z", Device: "host1", Fields: map[string]any{"name": "a", "claim": "thread one"}})
	if got := claimOf(); got != "thread one" {
		t.Errorf("claim after add = %q, want 'thread one'", got)
	}
	appendEv(synclog.Event{UID: uid, Op: "edit", TS: "2026-01-01T00:00:01Z", Fields: map[string]any{"claim": "https://github.com/o/r/pull/727"}})
	if got := claimOf(); got != "https://github.com/o/r/pull/727" {
		t.Errorf("claim after edit = %q", got)
	}
	appendEv(synclog.Event{UID: uid, Op: "status", TS: "2026-01-01T00:00:02Z", Fields: map[string]any{"status": "resolved", "claim": ""}})
	if got := claimOf(); got != "" {
		t.Errorf("claim after a status event with an empty claim = %q, want empty", got)
	}
}

// Event timestamps carry nanoseconds. A fold that truncates them to whole
// seconds drops the second of two writes made within one second, so the
// devices diverge.
func TestFold_AppliesEventsMadeInTheSameSecond(t *testing.T) {
	s := newTestStore(t)
	dir := t.TempDir()
	uid := synclog.NewULID()
	for _, ev := range []synclog.Event{
		{UID: uid, Op: "add", TS: "2026-01-01T10:00:00.050Z", Device: "host1", Fields: map[string]any{"name": "a", "due": "2026-12-12"}},
		{UID: uid, Op: "edit", TS: "2026-01-01T10:00:00.100Z", Fields: map[string]any{"due": ""}},
		{UID: uid, Op: "edit", TS: "2026-01-01T10:00:00.200Z", Fields: map[string]any{"claim": "thread one"}},
		{UID: uid, Op: "status", TS: "2026-01-01T10:00:00.300Z", Fields: map[string]any{"status": "resolved", "claim": ""}},
	} {
		if err := synclog.Append(dir, "host1", ev); err != nil {
			t.Fatalf("append: %v", err)
		}
	}

	if _, err := s.Fold(dir); err != nil {
		t.Fatalf("fold: %v", err)
	}

	it, err := s.GetByUID(uid)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if it.Due != "" {
		t.Errorf("due = %q, want empty (edit 50 ms after the add)", it.Due)
	}
	if it.Claim != "" || it.Status != "resolved" {
		t.Errorf("claim = %q, status = %q, want empty and resolved (status event after the claim edit)", it.Claim, it.Status)
	}
	if want := time.Date(2026, 1, 1, 10, 0, 0, 300_000_000, time.UTC); !it.UpdatedAt.Equal(want) {
		t.Errorf("updated_at = %v, want %v", it.UpdatedAt, want)
	}
}

// A late-arriving event older than the row's last write must not overwrite it,
// even when both fall in the same second.
func TestFold_OlderSameSecondEventLosesToNewerRow(t *testing.T) {
	s := newTestStore(t)
	dir := t.TempDir()
	uid := synclog.NewULID()
	appendEv := func(device string, ev synclog.Event) {
		t.Helper()
		if err := synclog.Append(dir, device, ev); err != nil {
			t.Fatalf("append: %v", err)
		}
		if _, err := s.Fold(dir); err != nil {
			t.Fatalf("fold: %v", err)
		}
	}

	appendEv("host1", synclog.Event{UID: uid, Op: "add", TS: "2026-01-01T10:00:00.050Z", Fields: map[string]any{"name": "a"}})
	appendEv("host1", synclog.Event{UID: uid, Op: "edit", TS: "2026-01-01T10:00:00.200Z", Fields: map[string]any{"name": "newer"}})
	appendEv("host2", synclog.Event{UID: uid, Op: "edit", TS: "2026-01-01T10:00:00.100Z", Fields: map[string]any{"name": "older"}})

	it, err := s.GetByUID(uid)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if it.Name != "newer" {
		t.Errorf("name = %q, want newer", it.Name)
	}
}

// A binary from before claims wrote close events without a claim field, so
// the fold clears the claim of an item the event closes.
func TestFold_CloseEventWithoutClaimFieldClearsTheClaim(t *testing.T) {
	for _, c := range []struct{ op, status string }{{"status", "resolved"}, {"status", "archived"}, {"edit", "resolved"}} {
		t.Run(c.op+" "+c.status, func(t *testing.T) {
			s := newTestStore(t)
			sink := &fakeSink{}
			s.SetSink(sink)
			dir := t.TempDir()
			uid := synclog.NewULID()
			for _, ev := range []synclog.Event{
				{UID: uid, Op: "add", TS: "2026-01-01T00:00:00Z", Device: "host1", Fields: map[string]any{"name": "a"}},
				{UID: uid, Op: "edit", TS: "2026-01-01T00:00:01Z", Fields: map[string]any{"claim": "thread one"}},
				{UID: uid, Op: c.op, TS: "2026-01-01T00:00:02Z", Fields: map[string]any{"status": c.status}},
			} {
				if err := synclog.Append(dir, "host1", ev); err != nil {
					t.Fatalf("append: %v", err)
				}
			}

			if _, err := s.Fold(dir); err != nil {
				t.Fatalf("fold: %v", err)
			}

			it, err := s.GetByUID(uid)
			if err != nil {
				t.Fatalf("get: %v", err)
			}
			if it.Status != c.status || it.Claim != "" {
				t.Errorf("status = %q, claim = %q, want %q and empty", it.Status, it.Claim, c.status)
			}
			if len(sink.events) != 0 {
				t.Errorf("fold emitted %d event(s)", len(sink.events))
			}
		})
	}
}

// A claim edit that sorts after the close (the claimer's UPDATE ran after the
// close, but its event was logged after it too) must not leave a closed item claimed.
func TestFold_ClaimEditAfterCloseLeavesTheItemUnclaimed(t *testing.T) {
	s := newTestStore(t)
	dir := t.TempDir()
	uid := synclog.NewULID()
	for _, ev := range []synclog.Event{
		{UID: uid, Op: "add", TS: "2026-01-01T00:00:00Z", Device: "host1", Fields: map[string]any{"name": "a"}},
		{UID: uid, Op: "status", TS: "2026-01-01T00:00:01Z", Fields: map[string]any{"status": "resolved", "claim": ""}},
		{UID: uid, Op: "edit", TS: "2026-01-01T00:00:02Z", Fields: map[string]any{"claim": "thread one"}},
	} {
		if err := synclog.Append(dir, "host1", ev); err != nil {
			t.Fatalf("append: %v", err)
		}
	}

	if _, err := s.Fold(dir); err != nil {
		t.Fatalf("fold: %v", err)
	}

	it, err := s.GetByUID(uid)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if it.Status != "resolved" || it.Claim != "" {
		t.Errorf("status = %q, claim = %q, want resolved and empty", it.Status, it.Claim)
	}
}

// RFC 3339 text order is not time order: "...05.3Z" sorts before "...05Z"
// because '.' sorts before 'Z'. The fold must order events by time, or an
// edit from another device is applied before the add it belongs to.
func TestFold_OrdersFractionalAndWholeSecondTimestampsByTime(t *testing.T) {
	s := newTestStore(t)
	dir := t.TempDir()
	uid := synclog.NewULID()
	for device, ev := range map[string]synclog.Event{
		"host1": {UID: uid, Op: "add", TS: "2026-01-01T10:00:05Z", Device: "host1", Fields: map[string]any{"name": "a"}},
		"host2": {UID: uid, Op: "edit", TS: "2026-01-01T10:00:05.3Z", Fields: map[string]any{"name": "edited"}},
	} {
		if err := synclog.Append(dir, device, ev); err != nil {
			t.Fatalf("append: %v", err)
		}
	}

	if _, err := s.Fold(dir); err != nil {
		t.Fatalf("fold: %v", err)
	}

	it, err := s.GetByUID(uid)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if it.Name != "edited" {
		t.Errorf("name = %q, want edited", it.Name)
	}
}

func TestFold_ClosedAddEventStoresNoClaim(t *testing.T) {
	s := newTestStore(t)
	dir := t.TempDir()
	for _, status := range []string{"resolved", "archived"} {
		uid := synclog.NewULID()
		ev := synclog.Event{UID: uid, Op: "add", TS: "2026-01-01T00:00:00Z", Device: "host1",
			Fields: map[string]any{"name": "a", "status": status, "claim": "thread one"}}
		if err := synclog.Append(dir, "host1", ev); err != nil {
			t.Fatalf("append: %v", err)
		}
		if _, err := s.Fold(dir); err != nil {
			t.Fatalf("fold: %v", err)
		}
		it, err := s.GetByUID(uid)
		if err != nil {
			t.Fatalf("get: %v", err)
		}
		if it.Claim != "" {
			t.Errorf("%s add event kept claim %q, want empty", status, it.Claim)
		}
	}
}
