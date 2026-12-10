package cmd

import (
	"fmt"
	"os/exec"
	"reflect"
	"strings"
	"testing"

	"github.com/svandragt/park/internal/park"
)

func chdirGitRepo(t *testing.T) {
	t.Helper()
	t.Chdir(t.TempDir())
	for _, args := range [][]string{
		{"init", "-q"},
		{"remote", "add", "origin", "https://github.com/x/y"},
		{"checkout", "-q", "-b", "feat"},
	} {
		if out, err := exec.Command("git", args...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
}

func TestRunShow_Current(t *testing.T) {
	chdirGitRepo(t)
	s := newTestStore(t)
	remote := "https://github.com/x/y"
	_, _ = s.Add(park.Item{Name: "on-feat", Remote: remote, Branch: "feat"})
	_, _ = s.Add(park.Item{Name: "on-other", Remote: remote, Branch: "other"})

	out := captureStdout(t, func() error { return RunShow(s, []string{"--current"}) })
	if !strings.Contains(out, "on-feat") || strings.Contains(out, "on-other") {
		t.Errorf("unexpected output:\n%s", out)
	}
}

func TestRunShow_CurrentNoMatch(t *testing.T) {
	chdirGitRepo(t)
	s := newTestStore(t)
	_, _ = s.Add(park.Item{Name: "on-other", Remote: "https://github.com/x/y", Branch: "other"})

	err := RunShow(s, []string{"--current"})
	if err == nil || err.Error() != "no active items for this remote and branch" {
		t.Fatalf("got %v", err)
	}
}

// show records a viewed/cli usage row without touching updated_at, which
// would reorder the lists.
func TestRunShow_RecordsViewed(t *testing.T) {
	chdirGitRepo(t)
	for name, args := range map[string]func(id int64) []string{
		"id":      func(id int64) []string { return []string{fmt.Sprint(id)} },
		"current": func(int64) []string { return []string{"--current"} },
	} {
		t.Run(name, func(t *testing.T) {
			s := newTestStore(t)
			id, _ := s.Add(park.Item{Name: "seen", Remote: "https://github.com/x/y", Branch: "feat"})
			if _, err := s.DB().Exec(`UPDATE parks SET updated_at = '2020-01-02 03:04:05'`); err != nil {
				t.Fatalf("seed: %v", err)
			}

			captureStdout(t, func() error { return RunShow(s, args(id)) })

			if got, want := usageRows(t, s), usageFor(t, s, "viewed", "cli", id); !reflect.DeepEqual(got, want) {
				t.Errorf("usage rows = %q, want %q", got, want)
			}
			var updated string
			if err := s.DB().QueryRow(`SELECT CAST(updated_at AS TEXT) FROM parks WHERE id = ?`, id).Scan(&updated); err != nil {
				t.Fatalf("select: %v", err)
			}
			if updated != "2020-01-02 03:04:05" {
				t.Errorf("updated_at changed to %q", updated)
			}
		})
	}
}

func TestRunShow_PrintsDueWhenSet(t *testing.T) {
	s := newTestStore(t)
	dated, _ := s.Add(park.Item{Name: "dated", Due: "2026-12-12"})
	plain, _ := s.Add(park.Item{Name: "plain"})

	out := captureStdout(t, func() error { return RunShow(s, []string{fmt.Sprint(dated)}) })
	if !strings.Contains(out, "Due: 2026-12-12") {
		t.Errorf("output missing the due date:\n%s", out)
	}
	out = captureStdout(t, func() error { return RunShow(s, []string{fmt.Sprint(plain)}) })
	if strings.Contains(out, "Due:") {
		t.Errorf("an item without a date printed a due line:\n%s", out)
	}
}

func TestRunShow_PrintsClaimWhenSet(t *testing.T) {
	s := newTestStore(t)
	taken, _ := s.Add(park.Item{Name: "taken", Claim: "https://github.com/o/r/pull/727"})
	free, _ := s.Add(park.Item{Name: "free"})

	out := captureStdout(t, func() error { return RunShow(s, []string{fmt.Sprint(taken)}) })
	if !strings.Contains(out, "claimed https://github.com/o/r/pull/727") {
		t.Errorf("output missing the claim:\n%s", out)
	}
	out = captureStdout(t, func() error { return RunShow(s, []string{fmt.Sprint(free)}) })
	if strings.Contains(out, "claimed") {
		t.Errorf("an unclaimed item printed a claim line:\n%s", out)
	}
}
