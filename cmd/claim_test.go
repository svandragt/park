package cmd

import (
	"testing"

	"github.com/svandragt/park/internal/park"
)

func TestRunClaim_StoresLinkAndUnclaimClearsIt(t *testing.T) {
	s := newTestStore(t)
	id, _ := s.Add(park.Item{Name: "foo"})

	out := captureStdout(t, func() error { return RunClaim(s, []string{"1", "a thread"}) })
	if got, _ := s.Get(id); got.Claim != "a thread" {
		t.Errorf("claim = %q, want 'a thread' (any non-empty text)", got.Claim)
	}
	if out == "" {
		t.Error("claim printed nothing")
	}

	captureStdout(t, func() error { return RunUnclaim(s, []string{"1"}) })
	if got, _ := s.Get(id); got.Claim != "" {
		t.Errorf("claim after unclaim = %q, want empty", got.Claim)
	}
}

func TestRunClaim_RejectsMissingLinkOrUnknownIDAndChangesNothing(t *testing.T) {
	s := newTestStore(t)
	id, _ := s.Add(park.Item{Name: "foo"})
	prior := "https://github.com/o/r/pull/1"
	s.Update(id, park.UpdateFields{Claim: &prior})

	for name, args := range map[string][]string{
		"no link":      {"1"},
		"empty link":   {"1", ""},
		"blank link":   {"1", "  "},
		"no arguments": {},
		"unknown id":   {"99", "x"},
	} {
		if err := RunClaim(s, args); err == nil {
			t.Errorf("%s: expected an error", name)
		}
	}
	if got, _ := s.Get(id); got.Claim != prior {
		t.Errorf("claim = %q, want unchanged %q", got.Claim, prior)
	}
	if err := RunUnclaim(s, []string{"99"}); err == nil {
		t.Error("unclaim of an unknown id: expected an error")
	}
}

func TestRunEdit_ClaimSetsAndClears(t *testing.T) {
	s := newTestStore(t)
	id, _ := s.Add(park.Item{Name: "foo"})

	if err := RunEdit(s, []string{"-", "--claim", "wyse session"}); err != nil {
		t.Fatalf("set: %v", err)
	}
	if got, _ := s.Get(id); got.Claim != "wyse session" {
		t.Errorf("claim = %q, want 'wyse session'", got.Claim)
	}
	if err := RunEdit(s, []string{"-", "--claim", ""}); err != nil {
		t.Fatalf("clear: %v", err)
	}
	if got, _ := s.Get(id); got.Claim != "" {
		t.Errorf("claim after clear = %q, want empty", got.Claim)
	}
}

func TestRunDoneAndArchive_ClearTheClaim(t *testing.T) {
	s := newTestStore(t)
	link := "https://github.com/o/r/pull/727"
	done, _ := s.Add(park.Item{Name: "finish me"})
	archived, _ := s.Add(park.Item{Name: "shelve me"})
	edited, _ := s.Add(park.Item{Name: "edit me"})
	for _, id := range []int64{done, archived, edited} {
		s.Update(id, park.UpdateFields{Claim: &link})
	}

	captureStdout(t, func() error { return RunDone(s, []string{"1"}) })
	captureStdout(t, func() error { return RunArchive(s, []string{"2"}) })
	captureStdout(t, func() error { return RunEdit(s, []string{"3", "--status", "resolved"}) })

	for _, id := range []int64{done, archived, edited} {
		if got, _ := s.Get(id); got.Claim != "" {
			t.Errorf("#%d: claim after closing = %q, want empty", id, got.Claim)
		}
	}
}

func TestClaimLabel(t *testing.T) {
	for link, want := range map[string]string{
		"https://github.com/o/r/pull/727":     "PR#727",
		"https://github.com/o/r/issues/12":    "issue#12",
		"https://github.com/o/r/pull/7/files": "https://github.com/o/r/pull/7/files",
		"https://gitlab.com/o/r/pull/727":     "https://gitlab.com/o/r/pull/727",
		"https://github.com/o/r":              "https://github.com/o/r",
		"wyse session":                        "wyse session",
	} {
		if got := claimLabel(link); got != want {
			t.Errorf("claimLabel(%q) = %q, want %q", link, got, want)
		}
	}
}
