package cmd

import (
	"testing"

	"github.com/svandragt/park/internal/park"
)

func TestRunAdd_StoresDue(t *testing.T) {
	t.Chdir(t.TempDir()) // no git remote, so add makes no network lookup
	s := newTestStore(t)

	if err := RunAdd(s, []string{"--name", "x", "--due", "2026-12-12"}); err != nil {
		t.Fatalf("add: %v", err)
	}
	got, _ := s.GetLast()
	if got.Due != "2026-12-12" {
		t.Errorf("due = %q, want 2026-12-12", got.Due)
	}
}

// A bad date must stop the command before anything reaches the database or
// the sync log.
func TestRunAdd_RejectsInvalidDueAndStoresNothing(t *testing.T) {
	t.Chdir(t.TempDir())
	for _, bad := range []string{"2026-13-01", "tomorrow", "2026-1-5", "2026-12-12T10:00", " 2026-12-12"} {
		t.Run(bad, func(t *testing.T) {
			s := newTestStore(t)
			err := RunAdd(s, []string{"--name", "x", "--due", bad})
			if err == nil {
				t.Fatalf("--due %q: expected an error", bad)
			}
			if items, _ := s.List(park.ListFilter{}); len(items) != 0 {
				t.Errorf("--due %q stored %d item(s)", bad, len(items))
			}
		})
	}
}
