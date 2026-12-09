package cmd

import (
	"strings"
	"testing"

	"github.com/svandragt/park/internal/park"
	"github.com/svandragt/park/internal/synclog"
)

// recSink records the events a store emits.
type recSink struct{ events []synclog.Event }

func (r *recSink) Emit(ev synclog.Event) error { r.events = append(r.events, ev); return nil }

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
		strings.Repeat("x", 60):               strings.Repeat("x", 60),
		strings.Repeat("é", 61):               strings.Repeat("é", 59) + "…",
	} {
		if got := claimLabel(link); got != want {
			t.Errorf("claimLabel(%q) = %q, want %q", link, got, want)
		}
	}
}

func TestRunClaim_RefusesAnotherHolderNamingIt(t *testing.T) {
	s := newTestStore(t)
	id, _ := s.Add(park.Item{Name: "foo"})
	held := "https://github.com/o/r/pull/1"
	s.Update(id, park.UpdateFields{Claim: &held})
	sink := &recSink{}
	s.SetSink(sink)

	err := RunClaim(s, []string{"1", "https://github.com/o/r/pull/2"})
	if err == nil {
		t.Fatal("expected an error for an item another session holds")
	}
	for _, want := range []string{held, "park edit 1 --claim"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q does not contain %q", err, want)
		}
	}
	if got, _ := s.Get(id); got.Claim != held {
		t.Errorf("claim = %q, want unchanged %q", got.Claim, held)
	}
	if len(sink.events) != 0 {
		t.Errorf("a refused claim emitted %d event(s)", len(sink.events))
	}
}

func TestRunClaim_SameLinkSucceedsAndWritesNothing(t *testing.T) {
	s := newTestStore(t)
	id, _ := s.Add(park.Item{Name: "foo"})
	held := "wyse session"
	s.Update(id, park.UpdateFields{Claim: &held})
	sink := &recSink{}
	s.SetSink(sink)

	out := captureStdout(t, func() error { return RunClaim(s, []string{"1", " wyse   session "}) })

	if !strings.Contains(out, "claimed") {
		t.Errorf("output = %q, want a success line", out)
	}
	if len(sink.events) != 0 {
		t.Errorf("re-claiming with the same link emitted %d event(s)", len(sink.events))
	}
}

func TestRunClaim_RefusesNonActiveItems(t *testing.T) {
	for _, status := range []string{"resolved", "archived"} {
		s := newTestStore(t)
		id, _ := s.Add(park.Item{Name: "foo"})
		s.SetStatus(id, status)
		sink := &recSink{}
		s.SetSink(sink)

		if err := RunClaim(s, []string{"1", "a thread"}); err == nil {
			t.Errorf("%s: expected an error", status)
		}
		if got, _ := s.Get(id); got.Claim != "" {
			t.Errorf("%s: claim = %q, want empty", status, got.Claim)
		}
		if len(sink.events) != 0 {
			t.Errorf("%s: a refused claim emitted %d event(s)", status, len(sink.events))
		}
	}
}

func TestRunClaim_NormalisesWhitespace(t *testing.T) {
	s := newTestStore(t)
	id, _ := s.Add(park.Item{Name: "foo"})

	captureStdout(t, func() error { return RunClaim(s, []string{"1", "line one\n\tline   two\n"}) })
	if got, _ := s.Get(id); got.Claim != "line one line two" {
		t.Errorf("claim = %q, want 'line one line two'", got.Claim)
	}

	other, _ := s.Add(park.Item{Name: "bar"})
	if err := RunClaim(s, []string{"2", " \n\t "}); err == nil {
		t.Error("a whitespace-only claim: expected the usage error")
	}
	if got, _ := s.Get(other); got.Claim != "" {
		t.Errorf("whitespace-only claim stored %q, want empty", got.Claim)
	}
}

func TestRunEdit_ClaimNormalisesWhitespaceAndReplaces(t *testing.T) {
	s := newTestStore(t)
	id, _ := s.Add(park.Item{Name: "foo"})
	old := "old holder"
	s.Update(id, park.UpdateFields{Claim: &old})

	if err := RunEdit(s, []string{"1", "--claim", "a\nb   c"}); err != nil {
		t.Fatalf("replace: %v", err)
	}
	if got, _ := s.Get(id); got.Claim != "a b c" {
		t.Errorf("claim = %q, want 'a b c' (replaced, one line)", got.Claim)
	}
	if err := RunEdit(s, []string{"1", "--claim", " \n "}); err != nil {
		t.Fatalf("clear: %v", err)
	}
	if got, _ := s.Get(id); got.Claim != "" {
		t.Errorf("whitespace-only --claim left %q, want empty", got.Claim)
	}
}

func TestRunEdit_ClaimIsRefusedOnAnItemThatIsNotActive(t *testing.T) {
	s := newTestStore(t)
	id, _ := s.Add(park.Item{Name: "foo"})
	s.SetStatus(id, "resolved")
	sink := &recSink{}
	s.SetSink(sink)

	if err := RunEdit(s, []string{"1", "--claim", "a thread"}); err == nil || !strings.Contains(err.Error(), "resolved") {
		t.Errorf("claim on a resolved item: error = %v, want one naming the status", err)
	}
	if err := RunEdit(s, []string{"1", "--claim", "a thread", "--status", "archived"}); err == nil {
		t.Error("claim with --status archived: expected an error")
	}
	if got, _ := s.Get(id); got.Claim != "" || got.Status != "resolved" {
		t.Errorf("claim = %q, status = %q, want empty and resolved", got.Claim, got.Status)
	}
	if len(sink.events) != 0 {
		t.Errorf("refused edits emitted %d event(s)", len(sink.events))
	}

	captureStdout(t, func() error { return RunEdit(s, []string{"1", "--claim", "a thread", "--status", "active"}) })
	if got, _ := s.Get(id); got.Claim != "a thread" || got.Status != "active" {
		t.Errorf("claim = %q, status = %q, want 'a thread' and active (reopened in the same edit)", got.Claim, got.Status)
	}

	if err := RunEdit(s, []string{"1", "--claim", "a thread", "--status", "resolved"}); err == nil {
		t.Error("claim with --status resolved on an active item: expected an error")
	}
}

func TestRunEdit_ClearingAClaimIsAllowedOnAnItemThatIsNotActive(t *testing.T) {
	s := newTestStore(t)
	id, _ := s.Add(park.Item{Name: "foo"})
	left := "left over"
	s.Update(id, park.UpdateFields{Claim: &left})
	s.DB().Exec(`UPDATE parks SET status = 'resolved' WHERE id = ?`, id)

	if err := RunEdit(s, []string{"1", "--claim", ""}); err != nil {
		t.Fatalf("clear: %v", err)
	}
	if got, _ := s.Get(id); got.Claim != "" {
		t.Errorf("claim = %q, want empty", got.Claim)
	}
}
