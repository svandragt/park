package cmd

import (
	"reflect"
	"strings"
	"testing"

	"github.com/svandragt/park/internal/park"
)

func TestRunSearch_FlagsAfterKeyword(t *testing.T) {
	s := newTestStore(t)
	id, _ := s.Add(park.Item{Name: "foo"})
	_ = s.SetStatus(id, "resolved")

	if err := RunSearch(s, []string{"foo", "--status", "all"}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestRunSearch_RecordsSurfacedItems(t *testing.T) {
	s := newTestStore(t)
	a, _ := s.Add(park.Item{Name: "widget one"})
	b, _ := s.Add(park.Item{Name: "widget two"})
	s.Add(park.Item{Name: "gadget"})

	captureStdout(t, func() error { return RunSearch(s, []string{"widget"}) })
	captureStdout(t, func() error { return RunSearch(s, []string{"nothing-matches-this"}) })

	if got, want := usageRows(t, s), usageFor(t, s, "surfaced", "search", a, b); !reflect.DeepEqual(got, want) {
		t.Errorf("usage rows = %q, want %q", got, want)
	}
}

func TestRunSearch_PrintsClaimWhenSet(t *testing.T) {
	s := newTestStore(t)
	s.Add(park.Item{Name: "widget taken", Claim: "https://github.com/o/r/pull/727"})
	s.Add(park.Item{Name: "widget free"})

	out := captureStdout(t, func() error { return RunSearch(s, []string{"widget"}) })

	if strings.Count(out, "claimed ") != 1 || !strings.Contains(out, "     claimed https://github.com/o/r/pull/727\n") {
		t.Errorf("want exactly one claimed line with the full link:\n%s", out)
	}
}
