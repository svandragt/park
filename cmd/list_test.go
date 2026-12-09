package cmd

import (
	"reflect"
	"strings"
	"testing"

	"github.com/svandragt/park/internal/park"
)

// Only a --tag list is a lookup; a bare list is a bulk listing and records nothing.
func TestRunList_RecordsSurfacedItemsOnlyWithTag(t *testing.T) {
	s := newTestStore(t)
	tagged, _ := s.Add(park.Item{Name: "tagged", Tags: "ABC-1"})
	s.Add(park.Item{Name: "other", Tags: "ABC-2"})

	captureStdout(t, func() error { return RunList(s, nil) })
	if got := usageRows(t, s); len(got) != 0 {
		t.Fatalf("a list without --tag recorded usage: %q", got)
	}

	captureStdout(t, func() error { return RunList(s, []string{"--tag", "ABC-1"}) })
	captureStdout(t, func() error { return RunList(s, []string{"--tag", "ABC-404"}) })

	if got, want := usageRows(t, s), usageFor(t, s, "surfaced", "list-tag", tagged); !reflect.DeepEqual(got, want) {
		t.Errorf("usage rows = %q, want %q", got, want)
	}
}

func TestRunList_PrintsDueWhenSet(t *testing.T) {
	s := newTestStore(t)
	s.Add(park.Item{Name: "dated", Due: "2026-12-12"})
	s.Add(park.Item{Name: "plain"})

	out := captureStdout(t, func() error { return RunList(s, nil) })

	if strings.Count(out, "due ") != 1 || !strings.Contains(out, "due 2026-12-12") {
		t.Errorf("want exactly one due line, 'due 2026-12-12':\n%s", out)
	}
}

func TestRunList_PrintsClaimWhenSet(t *testing.T) {
	s := newTestStore(t)
	s.Add(park.Item{Name: "taken", Claim: "https://github.com/o/r/pull/727"})
	s.Add(park.Item{Name: "free"})

	out := captureStdout(t, func() error { return RunList(s, nil) })

	if strings.Count(out, "claimed ") != 1 || !strings.Contains(out, "claimed https://github.com/o/r/pull/727") {
		t.Errorf("want exactly one claimed line with the full link:\n%s", out)
	}
}
