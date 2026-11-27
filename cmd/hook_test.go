package cmd

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/svandragt/park/internal/db"
	"github.com/svandragt/park/internal/park"
)

// newTestRepo creates a git repo with the given origin remote and returns its path.
func newTestRepo(t *testing.T, remote string) string {
	t.Helper()
	dir := t.TempDir()
	for _, args := range [][]string{
		{"init", "--quiet"},
		{"remote", "add", "origin", remote},
	} {
		c := exec.Command("git", append([]string{"-C", dir}, args...)...)
		if out, err := c.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	return dir
}

// usageRows returns the usage table as sorted "uid event source" strings.
func usageRows(t *testing.T, store *park.Store) []string {
	t.Helper()
	rows, err := store.DB().Query(`SELECT item_uid, event, source FROM usage`)
	if err != nil {
		t.Fatalf("select usage: %v", err)
	}
	defer rows.Close()
	var got []string
	for rows.Next() {
		var uid, event, source string
		if err := rows.Scan(&uid, &event, &source); err != nil {
			t.Fatalf("scan: %v", err)
		}
		got = append(got, uid+" "+event+" "+source)
	}
	sort.Strings(got)
	return got
}

// usageFor builds the usageRows entries for the given items.
func usageFor(t *testing.T, store *park.Store, event, source string, ids ...int64) []string {
	t.Helper()
	var want []string
	for _, id := range ids {
		it, err := store.Get(id)
		if err != nil {
			t.Fatalf("get %d: %v", id, err)
		}
		want = append(want, it.UID+" "+event+" "+source)
	}
	sort.Strings(want)
	return want
}

func TestHookRun_EmitsSessionContext(t *testing.T) {
	store := newTestStore(t)
	dir := newTestRepo(t, "https://github.com/svandragt/park")
	if _, err := store.Add(park.Item{Name: "Fix the widget", Remote: "https://github.com/svandragt/park"}); err != nil {
		t.Fatalf("add: %v", err)
	}

	var out bytes.Buffer
	if err := hookRun(store, strings.NewReader(`{"cwd":"`+dir+`"}`), &out, true); err != nil {
		t.Fatalf("hookRun: %v", err)
	}

	var got struct {
		SystemMessage      string `json:"systemMessage"`
		HookSpecificOutput struct {
			HookEventName     string `json:"hookEventName"`
			AdditionalContext string `json:"additionalContext"`
		} `json:"hookSpecificOutput"`
	}
	if err := json.Unmarshal(out.Bytes(), &got); err != nil {
		t.Fatalf("output is not valid JSON: %v\n%s", err, out.String())
	}
	if got.HookSpecificOutput.HookEventName != "SessionStart" {
		t.Errorf("hookEventName = %q, want SessionStart", got.HookSpecificOutput.HookEventName)
	}
	ctx := got.HookSpecificOutput.AdditionalContext
	if !strings.Contains(ctx, "Fix the widget") {
		t.Errorf("additionalContext missing item name:\n%s", ctx)
	}
	if !strings.Contains(ctx, "do not act on it unprompted") {
		t.Errorf("additionalContext missing the do-not-act clause:\n%s", ctx)
	}
	// The user only ever sees systemMessage; additionalContext goes to the
	// agent silently, which reads as "the hook never fired".
	if !strings.Contains(got.SystemMessage, "Fix the widget") {
		t.Errorf("systemMessage missing item name:\n%s", got.SystemMessage)
	}
}

// Claude Code shows the agent only the first 2 KB of hook output, so each
// item gets one line and the agent searches for the detail.
func TestHookRun_OneLinePerItem(t *testing.T) {
	store := newTestStore(t)
	dir := newTestRepo(t, "https://github.com/svandragt/park")
	id, err := store.Add(park.Item{
		Name:        "Fix the widget",
		Description: "The widget leaks memory",
		Tags:        "ABC-1,widget",
		Remote:      "https://github.com/svandragt/park",
	})
	if err != nil {
		t.Fatalf("add: %v", err)
	}
	if _, err := store.Add(park.Item{Name: "Untagged item", Remote: "https://github.com/svandragt/park"}); err != nil {
		t.Fatalf("add: %v", err)
	}

	ctx := hookContext(t, store, dir, false)

	if want := fmt.Sprintf("#%d  Fix the widget  [ABC-1,widget]\n", id); !strings.Contains(ctx, want) {
		t.Errorf("additionalContext missing line %q:\n%s", want, ctx)
	}
	if !strings.Contains(ctx, "  Untagged item\n") || strings.Contains(ctx, "Untagged item  [") {
		t.Errorf("untagged item should have no tags part:\n%s", ctx)
	}
	for _, unwanted := range []string{"The widget leaks memory", "https://github.com/svandragt/park"} {
		if strings.Contains(ctx, unwanted) {
			t.Errorf("additionalContext should not contain %q:\n%s", unwanted, ctx)
		}
	}
	if !strings.Contains(ctx, "park search") {
		t.Errorf("additionalContext should tell the agent to search:\n%s", ctx)
	}
}

// The compact index drops the bytes the preview cannot spare: tags the name
// or an earlier tag already contains, and the "#" before each id.
func TestHookRun_CompactDropsRedundantTags(t *testing.T) {
	store := newTestStore(t)
	dir := newTestRepo(t, "https://github.com/svandragt/park")
	id, err := store.Add(park.Item{
		Name:   "ABC-716: fix the widget",
		Tags:   "abc,ABC-716,widget,consent,Consent",
		Remote: "https://github.com/svandragt/park",
	})
	if err != nil {
		t.Fatalf("add: %v", err)
	}
	if _, err := store.Add(park.Item{Name: "Untagged item", Tags: "untagged", Remote: "https://github.com/svandragt/park"}); err != nil {
		t.Fatalf("add: %v", err)
	}

	ctx := hookContext(t, store, dir, true)

	if want := fmt.Sprintf("\n%d ABC-716: fix the widget [consent]\n", id); !strings.Contains(ctx, want) {
		t.Errorf("additionalContext missing line %q:\n%s", want, ctx)
	}
	if !strings.Contains(ctx, " Untagged item\n") {
		t.Errorf("item whose tags all repeat its name should have no tags part:\n%s", ctx)
	}
	for _, want := range []string{"do not act on it unprompted", "park search", "park list --tag"} {
		if !strings.Contains(ctx, want) {
			t.Errorf("compact preamble missing %q:\n%s", want, ctx)
		}
	}
}

func TestRunHook_CompactFlag(t *testing.T) {
	for _, tc := range []struct {
		args []string
		want bool
	}{
		{[]string{"run"}, true},
		{[]string{"run", "--compact=false"}, false},
	} {
		got, err := hookRunCompact(tc.args[1:])
		if err != nil || got != tc.want {
			t.Errorf("hookRunCompact(%v) = %v, %v; want %v", tc.args[1:], got, err, tc.want)
		}
	}
}

func hookContext(t *testing.T, store *park.Store, dir string, compact bool) string {
	t.Helper()
	var out bytes.Buffer
	if err := hookRun(store, strings.NewReader(`{"cwd":"`+dir+`"}`), &out, compact); err != nil {
		t.Fatalf("hookRun: %v", err)
	}
	var got struct {
		HookSpecificOutput struct {
			AdditionalContext string `json:"additionalContext"`
		} `json:"hookSpecificOutput"`
	}
	if err := json.Unmarshal(out.Bytes(), &got); err != nil {
		t.Fatalf("output is not valid JSON: %v\n%s", err, out.String())
	}
	return got.HookSpecificOutput.AdditionalContext
}

// The agent sees only the first 2048 bytes of additionalContext, so only the
// items whose index line ends inside them count as surfaced.
func TestHookRun_RecordsOnlyItemsWithinFirst2KB(t *testing.T) {
	for _, compact := range []bool{true, false} {
		t.Run(fmt.Sprintf("compact=%v", compact), func(t *testing.T) {
			store := newTestStore(t)
			dir := newTestRepo(t, testRemote)
			for i := range 40 {
				store.Add(park.Item{Name: fmt.Sprintf("Item %02d %s", i, strings.Repeat("x", 50)), Remote: testRemote})
			}

			ctx := hookContext(t, store, dir, compact)

			_, lines, _ := strings.Cut(ctx, "\n\n")
			offset := len(ctx) - len(lines)
			var visible []int64
			for _, line := range strings.Split(strings.TrimSuffix(lines, "\n"), "\n") {
				offset += len(line)
				if offset > 2048 {
					break
				}
				offset++ // the newline
				id, _ := strconv.ParseInt(strings.TrimPrefix(strings.Fields(line)[0], "#"), 10, 64)
				visible = append(visible, id)
			}
			if len(ctx) <= 2048 || len(visible) == 0 || len(visible) == 40 {
				t.Fatalf("test setup: context is %d bytes with %d visible lines; want a partial fit", len(ctx), len(visible))
			}

			want := usageFor(t, store, "surfaced", "session-hook", visible...)
			if got := usageRows(t, store); !reflect.DeepEqual(got, want) {
				t.Errorf("usage rows = %d, want the %d items within 2048 bytes", len(got), len(want))
			}
		})
	}
}

func TestHookRun_RecordsEveryItemWhenAllFit(t *testing.T) {
	store := newTestStore(t)
	dir := newTestRepo(t, testRemote)
	a, _ := store.Add(park.Item{Name: "one", Remote: testRemote})
	b, _ := store.Add(park.Item{Name: "two", Remote: testRemote})
	store.Add(park.Item{Name: "elsewhere", Remote: "https://github.com/other/repo"})

	hookContext(t, store, dir, true)

	if got, want := usageRows(t, store), usageFor(t, store, "surfaced", "session-hook", a, b); !reflect.DeepEqual(got, want) {
		t.Errorf("usage rows = %q, want %q", got, want)
	}
}

func TestHookRun_SilentWhenNothingParked(t *testing.T) {
	store := newTestStore(t)
	dir := newTestRepo(t, "https://github.com/svandragt/park")

	var out bytes.Buffer
	if err := hookRun(store, strings.NewReader(`{"cwd":"`+dir+`"}`), &out, true); err != nil {
		t.Fatalf("hookRun: %v", err)
	}
	if out.Len() != 0 {
		t.Errorf("expected no output, got %q", out.String())
	}
}

func TestHookRun_SilentOutsideGitRepo(t *testing.T) {
	store := newTestStore(t)
	dir := t.TempDir()

	var out bytes.Buffer
	if err := hookRun(store, strings.NewReader(`{"cwd":"`+dir+`"}`), &out, true); err != nil {
		t.Fatalf("hookRun: %v", err)
	}
	if out.Len() != 0 {
		t.Errorf("expected no output, got %q", out.String())
	}
}

func TestHookRun_SilentOnGarbagePayload(t *testing.T) {
	store := newTestStore(t)

	var out bytes.Buffer
	if err := hookRun(store, strings.NewReader("not json"), &out, true); err != nil {
		t.Fatalf("hookRun: %v", err)
	}
	if out.Len() != 0 {
		t.Errorf("expected no output, got %q", out.String())
	}
}

// sessionStartCommands returns every command string under hooks.SessionStart.
func sessionStartCommands(t *testing.T, path string) []string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	var cfg struct {
		Hooks struct {
			SessionStart []struct {
				Hooks []struct {
					Command string `json:"command"`
				} `json:"hooks"`
			} `json:"SessionStart"`
		} `json:"hooks"`
	}
	if err := json.Unmarshal(data, &cfg); err != nil {
		t.Fatalf("parse %s: %v\n%s", path, err, data)
	}
	var cmds []string
	for _, entry := range cfg.Hooks.SessionStart {
		for _, h := range entry.Hooks {
			cmds = append(cmds, h.Command)
		}
	}
	return cmds
}

func TestInstallHook_CreatesMissingFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nested", "settings.json")

	added, err := installHook(path, false)
	if err != nil {
		t.Fatalf("installHook: %v", err)
	}
	if !added {
		t.Error("expected added = true for a fresh file")
	}
	if cmds := sessionStartCommands(t, path); len(cmds) != 1 || cmds[0] != hookCommand {
		t.Errorf("commands = %v, want [%s]", cmds, hookCommand)
	}
}

func TestInstallHook_PreservesExistingHooks(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	existing := `{
  "model": "opus",
  "hooks": {
    "SessionStart": [
      {"hooks": [{"type": "command", "command": "someone-elses-hook"}]}
    ]
  }
}`
	if err := os.WriteFile(path, []byte(existing), 0600); err != nil {
		t.Fatalf("seed: %v", err)
	}

	if _, err := installHook(path, false); err != nil {
		t.Fatalf("installHook: %v", err)
	}

	cmds := sessionStartCommands(t, path)
	if len(cmds) != 2 || cmds[0] != "someone-elses-hook" || cmds[1] != hookCommand {
		t.Errorf("commands = %v, want [someone-elses-hook %s]", cmds, hookCommand)
	}

	data, _ := os.ReadFile(path)
	if !strings.Contains(string(data), `"model"`) {
		t.Errorf("unrelated settings keys were dropped:\n%s", data)
	}
}

func TestInstallHook_Idempotent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")

	if _, err := installHook(path, false); err != nil {
		t.Fatalf("first install: %v", err)
	}
	added, err := installHook(path, false)
	if err != nil {
		t.Fatalf("second install: %v", err)
	}
	if added {
		t.Error("expected added = false on second install")
	}
	if cmds := sessionStartCommands(t, path); len(cmds) != 1 {
		t.Errorf("commands = %v, want exactly one entry", cmds)
	}
}

const testRemote = "https://github.com/svandragt/park"

// hookFileOut runs hookFile for a tool call on file in repo dir and returns
// its raw output.
func hookFileOut(t *testing.T, store *park.Store, dir, sessionID, file string) string {
	t.Helper()
	payload, _ := json.Marshal(map[string]any{
		"cwd":        dir,
		"session_id": sessionID,
		"tool_input": map[string]any{"file_path": file},
	})
	var out bytes.Buffer
	if err := hookFile(store, bytes.NewReader(payload), &out); err != nil {
		t.Fatalf("hookFile: %v", err)
	}
	return out.String()
}

// hookFileLines returns the item lines of hookFile's additionalContext, or nil
// when it printed nothing.
func hookFileLines(t *testing.T, raw string) []string {
	t.Helper()
	if raw == "" {
		return nil
	}
	var got struct {
		HookSpecificOutput struct {
			HookEventName     string `json:"hookEventName"`
			AdditionalContext string `json:"additionalContext"`
		} `json:"hookSpecificOutput"`
	}
	if err := json.Unmarshal([]byte(raw), &got); err != nil {
		t.Fatalf("output is not valid JSON: %v\n%s", err, raw)
	}
	if got.HookSpecificOutput.HookEventName != "PostToolUse" {
		t.Errorf("hookEventName = %q, want PostToolUse", got.HookSpecificOutput.HookEventName)
	}
	preamble, lines, ok := strings.Cut(got.HookSpecificOutput.AdditionalContext, "\n\n")
	if !ok || !strings.Contains(preamble, "do not act unprompted") || !strings.Contains(preamble, "park show <id>") {
		t.Errorf("unexpected preamble %q", preamble)
	}
	return strings.Split(strings.TrimSuffix(lines, "\n"), "\n")
}

func TestHookFile_SurfacesItemNamingTheFile(t *testing.T) {
	t.Setenv("TMPDIR", t.TempDir())
	store := newTestStore(t)
	dir := newTestRepo(t, testRemote)
	id, _ := store.Add(park.Item{Name: "Leak in the hook", Body: "see cmd/hook.go", Remote: testRemote})
	store.Add(park.Item{Name: "Elsewhere", Body: "see cmd/hook.go", Remote: "https://github.com/other/repo"})
	store.Add(park.Item{Name: "Unrelated", Body: "see cmd/list.go", Remote: testRemote})

	lines := hookFileLines(t, hookFileOut(t, store, dir, "s1", filepath.Join(dir, "cmd", "hook.go")))

	if want := fmt.Sprintf("#%d  Leak in the hook", id); len(lines) != 1 || lines[0] != want {
		t.Errorf("lines = %q, want [%q]", lines, want)
	}
}

func TestHookFile_ShowsEachItemOncePerSession(t *testing.T) {
	t.Setenv("TMPDIR", t.TempDir())
	store := newTestStore(t)
	dir := newTestRepo(t, testRemote)
	store.Add(park.Item{Name: "Leak", Body: "cmd/hook.go", Remote: testRemote})
	file := filepath.Join(dir, "cmd", "hook.go")

	if hookFileOut(t, store, dir, "s1", file) == "" {
		t.Fatal("first call printed nothing")
	}
	if got := hookFileOut(t, store, dir, "s1", file); got != "" {
		t.Errorf("second call in the same session printed %q", got)
	}
	if hookFileOut(t, store, dir, "s2", file) == "" {
		t.Error("a new session printed nothing")
	}
	// No session_id means no record to dedupe against.
	for range 2 {
		if hookFileOut(t, store, dir, "", file) == "" {
			t.Error("a call without session_id printed nothing")
		}
	}
}

func TestHookFile_RecordsWhatItPrinted(t *testing.T) {
	t.Setenv("TMPDIR", t.TempDir())
	store := newTestStore(t)
	dir := newTestRepo(t, testRemote)
	a, _ := store.Add(park.Item{Name: "One", Body: "cmd/hook.go", Remote: testRemote})
	b, _ := store.Add(park.Item{Name: "Two", Body: "cmd/hook.go", Remote: testRemote})
	store.Add(park.Item{Name: "Unrelated", Body: "cmd/list.go", Remote: testRemote})
	file := filepath.Join(dir, "cmd", "hook.go")

	hookFileOut(t, store, dir, "s1", file)
	hookFileOut(t, store, dir, "s1", file) // dedup: prints nothing, so records nothing

	if got, want := usageRows(t, store), usageFor(t, store, "surfaced", "file-hook", a, b); !reflect.DeepEqual(got, want) {
		t.Errorf("usage rows = %q, want %q", got, want)
	}
}

func TestHookFile_SanitisesSessionID(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)
	store := newTestStore(t)
	dir := newTestRepo(t, testRemote)
	store.Add(park.Item{Name: "Leak", Body: "cmd/hook.go", Remote: testRemote})

	hookFileOut(t, store, dir, "../evil/id", filepath.Join(dir, "cmd", "hook.go"))

	if _, err := os.Stat(filepath.Join(tmp, "park-hook-evilid")); err != nil {
		t.Errorf("expected a sanitised record file: %v", err)
	}
}

func TestHookFile_FallsBackToBasename(t *testing.T) {
	t.Setenv("TMPDIR", t.TempDir())
	store := newTestStore(t)
	dir := newTestRepo(t, testRemote)
	id, _ := store.Add(park.Item{Name: "Moved file", Body: "hook.go used to live in src", Remote: testRemote})

	lines := hookFileLines(t, hookFileOut(t, store, dir, "s1", filepath.Join(dir, "cmd", "hook.go")))

	if want := fmt.Sprintf("#%d  Moved file", id); len(lines) != 1 || lines[0] != want {
		t.Errorf("lines = %q, want [%q]", lines, want)
	}
}

func TestHookFile_DropsBasenameMatchesWhenTooMany(t *testing.T) {
	t.Setenv("TMPDIR", t.TempDir())
	store := newTestStore(t)
	dir := newTestRepo(t, testRemote)
	for i := range 6 {
		store.Add(park.Item{Name: fmt.Sprintf("Page %d", i), Body: fmt.Sprintf("pages/p%d/index.php", i), Remote: testRemote})
	}

	if got := hookFileOut(t, store, dir, "s1", filepath.Join(dir, "x", "index.php")); got != "" {
		t.Errorf("expected no output for a basename shared by 6 items, got %q", got)
	}
}

func TestHookFile_ListsAtMostFiveItems(t *testing.T) {
	t.Setenv("TMPDIR", t.TempDir())
	store := newTestStore(t)
	dir := newTestRepo(t, testRemote)
	for i := range 7 {
		store.Add(park.Item{Name: fmt.Sprintf("Item %d", i), Body: "cmd/hook.go", Remote: testRemote})
	}

	lines := hookFileLines(t, hookFileOut(t, store, dir, "s1", filepath.Join(dir, "cmd", "hook.go")))

	if len(lines) != 5 {
		t.Errorf("got %d lines, want 5: %q", len(lines), lines)
	}
}

func TestHookFile_SilentOnBadInput(t *testing.T) {
	t.Setenv("TMPDIR", t.TempDir())
	store := newTestStore(t)
	dir := newTestRepo(t, testRemote)
	store.Add(park.Item{Name: "Leak", Body: "cmd/hook.go", Remote: testRemote})

	for name, payload := range map[string]string{
		"garbage":           "not json",
		"empty":             "",
		"no file_path":      `{"cwd":"` + dir + `","tool_input":{}}`,
		"no cwd":            `{"tool_input":{"file_path":"` + filepath.Join(dir, "cmd", "hook.go") + `"}}`,
		"outside the repo":  `{"cwd":"` + dir + `","tool_input":{"file_path":"/etc/cmd/hook.go"}}`,
		"relative path":     `{"cwd":"` + dir + `","tool_input":{"file_path":"cmd/hook.go"}}`,
		"cwd not a git dir": `{"cwd":"` + t.TempDir() + `","tool_input":{"file_path":"/x/cmd/hook.go"}}`,
	} {
		var out bytes.Buffer
		if err := hookFile(store, strings.NewReader(payload), &out); err != nil || out.Len() != 0 {
			t.Errorf("%s: err = %v, output = %q; want silence", name, err, out.String())
		}
	}
	if got := usageRows(t, store); len(got) != 0 {
		t.Errorf("bad input recorded usage: %q", got)
	}
}

// settingsHooks returns the matcher and command of every hooks.<event> entry.
func settingsHooks(t *testing.T, path, event string) [][2]string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	var cfg struct {
		Hooks map[string][]struct {
			Matcher string `json:"matcher"`
			Hooks   []struct {
				Command string `json:"command"`
			} `json:"hooks"`
		} `json:"hooks"`
	}
	if err := json.Unmarshal(data, &cfg); err != nil {
		t.Fatalf("parse %s: %v\n%s", path, err, data)
	}
	var got [][2]string
	for _, entry := range cfg.Hooks[event] {
		for _, h := range entry.Hooks {
			got = append(got, [2]string{entry.Matcher, h.Command})
		}
	}
	return got
}

func TestInstallHook_AddsPostToolUseWhenAsked(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")

	added, err := installHook(path, true)
	if err != nil || !added {
		t.Fatalf("installHook = %v, %v; want true, nil", added, err)
	}

	want := [][2]string{{"Read|Edit|Write|MultiEdit", "park hook file"}}
	if got := settingsHooks(t, path, "PostToolUse"); !reflect.DeepEqual(got, want) {
		t.Errorf("PostToolUse = %v, want %v", got, want)
	}
	if cmds := sessionStartCommands(t, path); len(cmds) != 1 || cmds[0] != hookCommand {
		t.Errorf("SessionStart commands = %v, want [%s]", cmds, hookCommand)
	}

	added, err = installHook(path, true)
	if err != nil || added {
		t.Errorf("second install = %v, %v; want false, nil", added, err)
	}
	if got := settingsHooks(t, path, "PostToolUse"); len(got) != 1 {
		t.Errorf("PostToolUse = %v, want exactly one entry", got)
	}
}

// An earlier park already wrote the SessionStart hook; the upgrade still has
// to add the PostToolUse one.
func TestInstallHook_AddsPostToolUseToExistingInstall(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	if _, err := installHook(path, false); err != nil {
		t.Fatalf("first install: %v", err)
	}

	added, err := installHook(path, true)
	if err != nil || !added {
		t.Fatalf("upgrade = %v, %v; want true, nil", added, err)
	}
	if got := settingsHooks(t, path, "PostToolUse"); len(got) != 1 {
		t.Errorf("PostToolUse = %v, want one entry", got)
	}
	if cmds := sessionStartCommands(t, path); len(cmds) != 1 {
		t.Errorf("SessionStart commands = %v, want exactly one entry", cmds)
	}
}

func TestInstallHook_SkipsPostToolUseWhenNotAsked(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hooks.json")
	if _, err := installHook(path, false); err != nil {
		t.Fatalf("installHook: %v", err)
	}
	if got := settingsHooks(t, path, "PostToolUse"); len(got) != 0 {
		t.Errorf("PostToolUse = %v, want none", got)
	}
}

// git runs a git command in dir and fails the test on error.
func git(t *testing.T, dir string, args ...string) {
	t.Helper()
	c := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@t", "-c", "commit.gpgSign=false"}, args...)...)
	if out, err := c.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v: %s", args, err, out)
	}
}

// contextNames returns the item names in additionalContext, in order.
func contextNames(ctx string, names ...string) []string {
	type at struct {
		name string
		pos  int
	}
	var found []at
	for _, n := range names {
		if i := strings.Index(ctx, n); i >= 0 {
			found = append(found, at{n, i})
		}
	}
	sort.Slice(found, func(i, j int) bool { return found[i].pos < found[j].pos })
	var got []string
	for _, f := range found {
		got = append(got, f.name)
	}
	return got
}

func TestHookRun_RanksBranchThenTicketKeyThenNewest(t *testing.T) {
	store := newTestStore(t)
	dir := newTestRepo(t, testRemote)
	git(t, dir, "checkout", "--quiet", "-b", "ABC-123-slug")
	store.Add(park.Item{Name: "on-branch", Remote: testRemote, Branch: "ABC-123-slug"})
	store.Add(park.Item{Name: "ticket-tagged", Remote: testRemote, Tags: "urgent,abc-123"})
	store.Add(park.Item{Name: "near-miss", Remote: testRemote, Tags: "ABC-1230"})
	store.Add(park.Item{Name: "newest-plain", Remote: testRemote, Branch: "main"})

	// hookRun runs in this test's directory, not dir, so the branch must come from cwd.
	ctx := hookContext(t, store, dir, true)

	want := []string{"on-branch", "ticket-tagged", "newest-plain", "near-miss"}
	if got := contextNames(ctx, want...); !reflect.DeepEqual(got, want) {
		t.Errorf("order = %q, want %q\n%s", got, want, ctx)
	}
}

func TestHookRun_DetachedHeadKeepsNewestFirst(t *testing.T) {
	store := newTestStore(t)
	dir := newTestRepo(t, testRemote)
	git(t, dir, "commit", "--quiet", "--allow-empty", "-m", "x")
	git(t, dir, "checkout", "--quiet", "--detach")
	store.Add(park.Item{Name: "older", Remote: testRemote})
	store.Add(park.Item{Name: "newer", Remote: testRemote})

	want := []string{"newer", "older"}
	if got := contextNames(hookContext(t, store, dir, true), want...); !reflect.DeepEqual(got, want) {
		t.Errorf("order = %q, want %q", got, want)
	}
}

// An old item for this branch must move inside the 2 KB the agent sees.
func TestHookRun_RecordsRankedItemsWithin2KB(t *testing.T) {
	store := newTestStore(t)
	dir := newTestRepo(t, testRemote)
	git(t, dir, "checkout", "--quiet", "-b", "1234-slug")
	old, _ := store.Add(park.Item{Name: "old ticket item", Remote: testRemote, Tags: "1234"})
	for i := range 40 {
		store.Add(park.Item{Name: fmt.Sprintf("Item %02d %s", i, strings.Repeat("x", 50)), Remote: testRemote})
	}

	hookContext(t, store, dir, true)

	want := usageFor(t, store, "surfaced", "session-hook", old)[0]
	if got := usageRows(t, store); !slices.Contains(got, want) {
		t.Errorf("usage rows lack %q", want)
	}
}

func TestTicketKey(t *testing.T) {
	for branch, want := range map[string]string{
		"ABC-123-slug":         "ABC-123",
		"abc-123-slug":         "ABC-123",
		"ABC-123":              "ABC-123",
		"1234-slug":            "1234",
		"1234":                 "1234",
		"main":                 "",
		"":                     "",
		"feature/x":            "",
		"ABC-slug":             "",
		"ABC-123/fix-login":    "ABC-123",
		"ABC-123_slug":         "ABC-123",
		"feature/ABC-123-slug": "ABC-123",
		"user/1234-slug":       "1234",
		"feature/login":        "",
	} {
		if got := ticketKey(branch); got != want {
			t.Errorf("ticketKey(%q) = %q, want %q", branch, got, want)
		}
	}
}

// hookPromptOut runs hookPrompt for a prompt submitted in repo dir and returns
// its raw output.
func hookPromptOut(t *testing.T, store *park.Store, dir, sessionID, prompt string) string {
	t.Helper()
	payload, _ := json.Marshal(map[string]any{"cwd": dir, "session_id": sessionID, "prompt": prompt})
	var out bytes.Buffer
	if err := hookPrompt(store, bytes.NewReader(payload), &out); err != nil {
		t.Fatalf("hookPrompt: %v", err)
	}
	return out.String()
}

// hookPromptLines returns the item lines of hookPrompt's additionalContext, or
// nil when it printed nothing.
func hookPromptLines(t *testing.T, raw string) []string {
	t.Helper()
	if raw == "" {
		return nil
	}
	var got struct {
		HookSpecificOutput struct {
			HookEventName     string `json:"hookEventName"`
			AdditionalContext string `json:"additionalContext"`
		} `json:"hookSpecificOutput"`
	}
	if err := json.Unmarshal([]byte(raw), &got); err != nil {
		t.Fatalf("output is not valid JSON: %v\n%s", err, raw)
	}
	if got.HookSpecificOutput.HookEventName != "UserPromptSubmit" {
		t.Errorf("hookEventName = %q, want UserPromptSubmit", got.HookSpecificOutput.HookEventName)
	}
	preamble, lines, ok := strings.Cut(got.HookSpecificOutput.AdditionalContext, "\n\n")
	if !ok || !strings.Contains(preamble, "do not act unprompted") || !strings.Contains(preamble, "park show <id>") {
		t.Errorf("unexpected preamble %q", preamble)
	}
	return strings.Split(strings.TrimSuffix(lines, "\n"), "\n")
}

func TestHookPrompt_SurfacesItemNamedByTicketNumber(t *testing.T) {
	t.Setenv("TMPDIR", t.TempDir())
	store := newTestStore(t)
	dir := newTestRepo(t, testRemote)
	id, _ := store.Add(park.Item{Name: "1234: PHP upgrade", Remote: testRemote})
	store.Add(park.Item{Name: "Unrelated", Remote: testRemote})

	lines := hookPromptLines(t, hookPromptOut(t, store, dir, "s1", "what about 1234?"))

	if want := fmt.Sprintf("#%d  1234: PHP upgrade", id); len(lines) != 1 || lines[0] != want {
		t.Errorf("lines = %q, want [%q]", lines, want)
	}
}

func TestHookPrompt_SurfacesItemNamedByTicketKey(t *testing.T) {
	t.Setenv("TMPDIR", t.TempDir())
	store := newTestStore(t)
	dir := newTestRepo(t, testRemote)
	id, _ := store.Add(park.Item{Name: "ABC-91 chase the supplier", Remote: testRemote})

	lines := hookPromptLines(t, hookPromptOut(t, store, dir, "s1", "post the update on ABC-91"))

	if want := fmt.Sprintf("#%d  ABC-91 chase the supplier", id); len(lines) != 1 || lines[0] != want {
		t.Errorf("lines = %q, want [%q]", lines, want)
	}
}

func TestHookPrompt_SurfacesItemForPullRequestForm(t *testing.T) {
	t.Setenv("TMPDIR", t.TempDir())
	store := newTestStore(t)
	dir := newTestRepo(t, testRemote)
	id, _ := store.Add(park.Item{Name: "PR#567 review comments", Remote: testRemote})

	lines := hookPromptLines(t, hookPromptOut(t, store, dir, "s1", "fix pr#567"))

	if want := fmt.Sprintf("#%d  PR#567 review comments", id); len(lines) != 1 || lines[0] != want {
		t.Errorf("lines = %q, want [%q]", lines, want)
	}
}

func TestHookPrompt_ListsAtMostThreeItemsThenTheRest(t *testing.T) {
	t.Setenv("TMPDIR", t.TempDir())
	store := newTestStore(t)
	dir := newTestRepo(t, testRemote)
	for i := range 4 {
		store.Add(park.Item{Name: fmt.Sprintf("1234 part %d", i), Remote: testRemote})
	}

	first := hookPromptLines(t, hookPromptOut(t, store, dir, "s1", "status of 1234"))
	second := hookPromptLines(t, hookPromptOut(t, store, dir, "s1", "status of 1234"))

	if len(first) != 3 || len(second) != 1 {
		t.Errorf("got %d then %d lines, want 3 then 1: %q %q", len(first), len(second), first, second)
	}
	if got := hookPromptOut(t, store, dir, "s1", "status of 1234"); got != "" {
		t.Errorf("third call printed %q", got)
	}
}

func TestHookPrompt_ShowsEachItemOncePerSession(t *testing.T) {
	t.Setenv("TMPDIR", t.TempDir())
	store := newTestStore(t)
	dir := newTestRepo(t, testRemote)
	store.Add(park.Item{Name: "1234: PHP upgrade", Remote: testRemote})

	if hookPromptOut(t, store, dir, "s1", "about 1234") == "" {
		t.Fatal("first call printed nothing")
	}
	if got := hookPromptOut(t, store, dir, "s1", "about 1234"); got != "" {
		t.Errorf("second call in the same session printed %q", got)
	}
	if hookPromptOut(t, store, dir, "s2", "about 1234") == "" {
		t.Error("a new session printed nothing")
	}
}

func TestHookPrompt_RecordsWhatItPrinted(t *testing.T) {
	t.Setenv("TMPDIR", t.TempDir())
	store := newTestStore(t)
	dir := newTestRepo(t, testRemote)
	a, _ := store.Add(park.Item{Name: "1234 one", Remote: testRemote})
	b, _ := store.Add(park.Item{Name: "1234 two", Remote: testRemote})
	store.Add(park.Item{Name: "Unrelated", Remote: testRemote})

	hookPromptOut(t, store, dir, "s1", "about 1234")
	hookPromptOut(t, store, dir, "s1", "about 1234") // dedup: prints nothing, so records nothing

	if got, want := usageRows(t, store), usageFor(t, store, "surfaced", "prompt-hook", a, b); !reflect.DeepEqual(got, want) {
		t.Errorf("usage rows = %q, want %q", got, want)
	}
}

func TestHookPrompt_SilentWhenNothingMatchesTheName(t *testing.T) {
	t.Setenv("TMPDIR", t.TempDir())
	store := newTestStore(t)
	dir := newTestRepo(t, testRemote)
	store.Add(park.Item{Name: "1234: PHP upgrade", Remote: testRemote})
	store.Add(park.Item{Name: "Body only", Body: "see 4242 and ABC-9000", Remote: testRemote})
	store.Add(park.Item{Name: "001 leading zero", Remote: testRemote})
	store.Add(park.Item{Name: "7777 elsewhere", Remote: "https://github.com/other/repo"})

	for name, prompt := range map[string]string{
		"51 words":     strings.Repeat("word ", 50) + "1234",
		"no number":    "what about the PHP upgrade?",
		"two digits":   "what about 12?",
		"body only":    "what about 4242 and ABC-9000?",
		"leading zero": "what about 001?",
		"other remote": "what about 7777?",
	} {
		if got := hookPromptOut(t, store, dir, "s1", prompt); got != "" {
			t.Errorf("%s: printed %q", name, got)
		}
	}
	if got := usageRows(t, store); len(got) != 0 {
		t.Errorf("silent prompts recorded usage: %q", got)
	}
}

func TestHookPrompt_AcceptsFiftyWords(t *testing.T) {
	t.Setenv("TMPDIR", t.TempDir())
	store := newTestStore(t)
	dir := newTestRepo(t, testRemote)
	store.Add(park.Item{Name: "1234: PHP upgrade", Remote: testRemote})

	if hookPromptOut(t, store, dir, "s1", strings.Repeat("word ", 49)+"1234") == "" {
		t.Error("a 50-word prompt printed nothing")
	}
}

func TestHookPrompt_SilentOnBadInput(t *testing.T) {
	t.Setenv("TMPDIR", t.TempDir())
	store := newTestStore(t)
	dir := newTestRepo(t, testRemote)
	store.Add(park.Item{Name: "1234: PHP upgrade", Remote: testRemote})
	noRemote := t.TempDir()
	if out, err := exec.Command("git", "-C", noRemote, "init", "--quiet").CombinedOutput(); err != nil {
		t.Fatalf("git init: %v: %s", err, out)
	}

	for name, payload := range map[string]string{
		"garbage":             "not json",
		"empty":               "",
		"empty prompt":        `{"cwd":"` + dir + `","prompt":""}`,
		"no prompt":           `{"cwd":"` + dir + `"}`,
		"no cwd":              `{"prompt":"about 1234"}`,
		"cwd not a git dir":   `{"cwd":"` + t.TempDir() + `","prompt":"about 1234"}`,
		"repo with no remote": `{"cwd":"` + noRemote + `","prompt":"about 1234"}`,
	} {
		var out bytes.Buffer
		if err := hookPrompt(store, strings.NewReader(payload), &out); err != nil || out.Len() != 0 {
			t.Errorf("%s: err = %v, output = %q; want silence", name, err, out.String())
		}
	}
	if got := usageRows(t, store); len(got) != 0 {
		t.Errorf("bad input recorded usage: %q", got)
	}
}

func TestPromptTerms(t *testing.T) {
	for _, tc := range []struct {
		prompt string
		want   []string
	}{
		{"what about 1234?", []string{"1234"}},
		{"post the update on ABC-91", []string{"ABC-91"}},
		{"fix pr#567", []string{"567"}},
		{"resume park#938", nil},
		{"park#938 and 1234", []string{"1234"}},
		{"ABC-740 and 1234", []string{"ABC-740", "1234"}},
		{"ABC-740 is the same as 740", []string{"ABC-740"}}, // the key's own number adds nothing
		{"1234 and 1234 again", []string{"1234"}},
		{"001 and 0123 and 12", nil},
		{"nothing to see", nil},
		{strings.Repeat("word ", 50) + "1234", nil},
	} {
		if got := promptTerms(tc.prompt); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("promptTerms(%q) = %q, want %q", tc.prompt, got, tc.want)
		}
	}
}

func TestPromptParkIDs(t *testing.T) {
	for _, tc := range []struct {
		prompt string
		want   []int64
	}{
		{"resume park#938", []int64{938}},
		{"PARK#12 and Park#7 and park#12", []int64{12, 7}},
		{"pr#567", nil},
		{"nothing", nil},
		{strings.Repeat("word ", 50) + "park#1", nil},
	} {
		if got := promptParkIDs(tc.prompt); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("promptParkIDs(%q) = %v, want %v", tc.prompt, got, tc.want)
		}
	}
}

func TestHookPrompt_ParkRefShowsItemByID(t *testing.T) {
	t.Setenv("TMPDIR", t.TempDir())
	store := newTestStore(t)
	dir := newTestRepo(t, testRemote)
	id, _ := store.Add(park.Item{Name: "Prompt hook follow-up", Remote: testRemote})

	for _, prompt := range []string{fmt.Sprintf("resume park#%d", id), fmt.Sprintf("PARK#%d", id)} {
		t.Setenv("TMPDIR", t.TempDir())
		lines := hookPromptLines(t, hookPromptOut(t, store, dir, "s1", prompt))
		if want := fmt.Sprintf("#%d  Prompt hook follow-up", id); len(lines) != 1 || lines[0] != want {
			t.Errorf("%q: lines = %q, want [%q]", prompt, lines, want)
		}
	}
}

func TestHookPrompt_ParkRefSkipsResolvedItem(t *testing.T) {
	t.Setenv("TMPDIR", t.TempDir())
	store := newTestStore(t)
	dir := newTestRepo(t, testRemote)
	id, _ := store.Add(park.Item{Name: "Finished", Remote: testRemote})
	if err := store.SetStatus(id, "resolved"); err != nil {
		t.Fatal(err)
	}

	if got := hookPromptOut(t, store, dir, "s1", fmt.Sprintf("park#%d", id)); got != "" {
		t.Errorf("printed %q", got)
	}
}

func TestHookPrompt_ParkRefShowsItemOnAnotherRemoteOrNoRemote(t *testing.T) {
	t.Setenv("TMPDIR", t.TempDir())
	store := newTestStore(t)
	dir := newTestRepo(t, testRemote)
	id, _ := store.Add(park.Item{Name: "Elsewhere", Remote: "https://github.com/other/repo"})
	noRemote := t.TempDir()
	if out, err := exec.Command("git", "-C", noRemote, "init", "--quiet").CombinedOutput(); err != nil {
		t.Fatalf("git init: %v: %s", err, out)
	}

	for _, d := range []string{dir, noRemote} {
		t.Setenv("TMPDIR", t.TempDir())
		if lines := hookPromptLines(t, hookPromptOut(t, store, d, "s1", fmt.Sprintf("park#%d", id))); len(lines) != 1 {
			t.Errorf("cwd %s: lines = %q, want one", d, lines)
		}
	}
}

func TestHookPrompt_ParkRefIsNotSearchedAsNumber(t *testing.T) {
	t.Setenv("TMPDIR", t.TempDir())
	store := newTestStore(t)
	dir := newTestRepo(t, testRemote)
	store.Add(park.Item{Name: "938 other", Remote: testRemote})

	if got := hookPromptOut(t, store, dir, "s1", "park#938"); got != "" {
		t.Errorf("printed %q", got)
	}
}

func TestHookPrompt_ParkRefItemsComeBeforeNameMatches(t *testing.T) {
	t.Setenv("TMPDIR", t.TempDir())
	store := newTestStore(t)
	dir := newTestRepo(t, testRemote)
	store.Add(park.Item{Name: "1234 name match", Remote: testRemote})
	id, _ := store.Add(park.Item{Name: "Named by id", Remote: testRemote})

	lines := hookPromptLines(t, hookPromptOut(t, store, dir, "s1", fmt.Sprintf("1234 and park#%d", id)))
	if len(lines) != 2 || lines[0] != fmt.Sprintf("#%d  Named by id", id) {
		t.Errorf("lines = %q, want the ID item first of two", lines)
	}
}

func TestHookPrompt_ParkRefShowsEachTimeItIsNamed(t *testing.T) {
	t.Setenv("TMPDIR", t.TempDir())
	store := newTestStore(t)
	dir := newTestRepo(t, testRemote)
	id, _ := store.Add(park.Item{Name: "Named by id", Remote: testRemote})

	for i := 0; i < 2; i++ {
		if lines := hookPromptLines(t, hookPromptOut(t, store, dir, "s1", fmt.Sprintf("about park#%d", id))); len(lines) != 1 {
			t.Errorf("call %d: lines = %q, want one", i, lines)
		}
	}
}

func TestHookPrompt_ParkRefShowsItemAlreadyShownByNameMatch(t *testing.T) {
	t.Setenv("TMPDIR", t.TempDir())
	store := newTestStore(t)
	dir := newTestRepo(t, testRemote)
	id, _ := store.Add(park.Item{Name: "1234 name match", Remote: testRemote})

	hookPromptOut(t, store, dir, "s1", "about 1234")
	if lines := hookPromptLines(t, hookPromptOut(t, store, dir, "s1", fmt.Sprintf("park#%d", id))); len(lines) != 1 {
		t.Errorf("lines = %q, want one", lines)
	}
}

func TestHookPrompt_ParkRefRecordsNoUsageButNameMatchDoes(t *testing.T) {
	t.Setenv("TMPDIR", t.TempDir())
	store := newTestStore(t)
	dir := newTestRepo(t, testRemote)
	byName, _ := store.Add(park.Item{Name: "1234 name match", Remote: testRemote})
	id, _ := store.Add(park.Item{Name: "Named by id", Remote: testRemote})

	hookPromptOut(t, store, dir, "s1", fmt.Sprintf("1234 and park#%d", id))
	want := usageFor(t, store, "surfaced", "prompt-hook", byName)
	if got := usageRows(t, store); !reflect.DeepEqual(got, want) {
		t.Errorf("usage = %q, want %q", got, want)
	}
}

func TestHookPrompt_ParkRefItemsAreNotCappedButNameMatchesAre(t *testing.T) {
	t.Setenv("TMPDIR", t.TempDir())
	store := newTestStore(t)
	dir := newTestRepo(t, testRemote)
	var ids []int64
	for i := range 4 {
		id, _ := store.Add(park.Item{Name: fmt.Sprintf("Named by id %d", i), Remote: testRemote})
		ids = append(ids, id)
	}
	var byName []int64
	for i := range 2 {
		id, _ := store.Add(park.Item{Name: fmt.Sprintf("1234 match %d", i), Remote: testRemote})
		byName = append(byName, id)
	}
	prompt := fmt.Sprintf("1234 park#%d park#%d park#%d park#%d", ids[0], ids[1], ids[2], ids[3])

	lines := hookPromptLines(t, hookPromptOut(t, store, dir, "s1", prompt))
	if len(lines) != 6 {
		t.Fatalf("lines = %q, want 6", lines)
	}
	for i, id := range ids {
		if want := fmt.Sprintf("#%d  Named by id %d", id, i); lines[i] != want {
			t.Errorf("line %d = %q, want %q", i, lines[i], want)
		}
	}
	want := usageFor(t, store, "surfaced", "prompt-hook", byName...)
	if got := usageRows(t, store); !reflect.DeepEqual(got, want) {
		t.Errorf("usage = %q, want %q", got, want)
	}
}

func TestHookPrompt_CapsNameMatchesAtThreeBesideParkRefs(t *testing.T) {
	t.Setenv("TMPDIR", t.TempDir())
	store := newTestStore(t)
	dir := newTestRepo(t, testRemote)
	id, _ := store.Add(park.Item{Name: "Named by id", Remote: testRemote})
	for i := range 4 {
		store.Add(park.Item{Name: fmt.Sprintf("1234 match %d", i), Remote: testRemote})
	}

	lines := hookPromptLines(t, hookPromptOut(t, store, dir, "s1", fmt.Sprintf("1234 park#%d", id)))
	if len(lines) != 4 {
		t.Errorf("lines = %q, want 1 ID line and 3 name lines", lines)
	}
}

// stdinFrom makes os.Stdin read payload for the rest of the test.
func stdinFrom(t *testing.T, payload string) {
	t.Helper()
	f, err := os.Create(filepath.Join(t.TempDir(), "stdin"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString(payload); err != nil {
		t.Fatal(err)
	}
	f.Seek(0, 0)
	old := os.Stdin
	os.Stdin = f
	t.Cleanup(func() { os.Stdin = old; f.Close() })
}

// Most prompts name no ticket, so the hook must not open the database for them.
func TestHookPromptCLI_OpensNoDatabaseWithoutTerms(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "park.db")
	stdinFrom(t, `{"cwd":"/","session_id":"s","prompt":"what is next?"}`)

	if out := captureStdout(t, func() error { return hookPromptCLI(dbPath) }); out != "" {
		t.Errorf("printed %q", out)
	}
	if _, err := os.Stat(dbPath); !os.IsNotExist(err) {
		t.Errorf("the database was opened: stat err = %v", err)
	}
}

func TestHookPromptCLI_SilentWhenDatabaseCannotOpen(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "missing-dir", "park.db")
	stdinFrom(t, `{"cwd":"/","session_id":"s","prompt":"about 1234"}`)

	if out := captureStdout(t, func() error { return hookPromptCLI(dbPath) }); out != "" {
		t.Errorf("printed %q", out)
	}
}

func TestRunHook_PromptDispatches(t *testing.T) {
	t.Setenv("TMPDIR", t.TempDir())
	dbPath := filepath.Join(t.TempDir(), "park.db")
	dir := newTestRepo(t, testRemote)
	conn, err := db.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	store := park.New(conn)
	store.Add(park.Item{Name: "1234: PHP upgrade", Remote: testRemote})
	conn.Close()
	stdinFrom(t, `{"cwd":"`+dir+`","session_id":"s","prompt":"about 1234"}`)

	out := captureStdout(t, func() error { return RunHook(dbPath, []string{"prompt"}) })

	if !strings.Contains(out, "1234: PHP upgrade") {
		t.Errorf("output = %q, want the item", out)
	}
}

func TestInstallHook_AddsUserPromptSubmitWhenAsked(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")

	added, err := installHook(path, true)
	if err != nil || !added {
		t.Fatalf("installHook = %v, %v; want true, nil", added, err)
	}

	want := [][2]string{{"", "park hook prompt"}}
	if got := settingsHooks(t, path, "UserPromptSubmit"); !reflect.DeepEqual(got, want) {
		t.Errorf("UserPromptSubmit = %v, want %v", got, want)
	}

	added, err = installHook(path, true)
	if err != nil || added {
		t.Errorf("second install = %v, %v; want false, nil", added, err)
	}
	if got := settingsHooks(t, path, "UserPromptSubmit"); len(got) != 1 {
		t.Errorf("UserPromptSubmit = %v, want exactly one entry", got)
	}
}

// An install that predates the prompt hook still has to gain it, and keep the
// UserPromptSubmit hooks the user wrote.
func TestInstallHook_AddsUserPromptSubmitToExistingInstall(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	existing := `{"hooks":{
  "SessionStart":[{"hooks":[{"type":"command","command":"park hook run"}]}],
  "PostToolUse":[{"matcher":"Read|Edit|Write|MultiEdit","hooks":[{"type":"command","command":"park hook file"}]}],
  "UserPromptSubmit":[{"hooks":[{"type":"command","command":"echo mine"}]}]
}}`
	if err := os.WriteFile(path, []byte(existing), 0600); err != nil {
		t.Fatal(err)
	}

	added, err := installHook(path, true)
	if err != nil || !added {
		t.Fatalf("upgrade = %v, %v; want true, nil", added, err)
	}

	want := [][2]string{{"", "echo mine"}, {"", "park hook prompt"}}
	if got := settingsHooks(t, path, "UserPromptSubmit"); !reflect.DeepEqual(got, want) {
		t.Errorf("UserPromptSubmit = %v, want %v", got, want)
	}
	if got := settingsHooks(t, path, "PostToolUse"); len(got) != 1 {
		t.Errorf("PostToolUse = %v, want exactly one entry", got)
	}
}

func TestInstallHook_SkipsUserPromptSubmitWhenNotAsked(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hooks.json")
	if _, err := installHook(path, false); err != nil {
		t.Fatalf("installHook: %v", err)
	}
	if got := settingsHooks(t, path, "UserPromptSubmit"); len(got) != 0 {
		t.Errorf("UserPromptSubmit = %v, want none", got)
	}
}

// Items ranked below the first fetch still surface once the better matches
// have all been shown in the session.
func TestHookPrompt_EventuallyShowsEveryMatch(t *testing.T) {
	t.Setenv("TMPDIR", t.TempDir())
	store := newTestStore(t)
	dir := newTestRepo(t, testRemote)
	const n = 25
	for i := range n {
		store.Add(park.Item{Name: fmt.Sprintf("1234 part %d", i), Remote: testRemote})
	}
	seen := map[string]bool{}
	for range n {
		for _, l := range hookPromptLines(t, hookPromptOut(t, store, dir, "s1", "status of 1234")) {
			seen[l] = true
		}
	}
	if len(seen) != n {
		t.Errorf("showed %d distinct items over the session, want %d", len(seen), n)
	}
}

// An item named as park#<id> that also matches a term prints once and
// records no usage row.
func TestHookPrompt_ParkRefAndNameMatchPrintOnce(t *testing.T) {
	t.Setenv("TMPDIR", t.TempDir())
	store := newTestStore(t)
	dir := newTestRepo(t, testRemote)
	id, _ := store.Add(park.Item{Name: "1234 both ways", Remote: testRemote})

	lines := hookPromptLines(t, hookPromptOut(t, store, dir, "s1", fmt.Sprintf("1234 and park#%d", id)))
	if len(lines) != 1 {
		t.Errorf("lines = %q, want one", lines)
	}
	if got := usageRows(t, store); len(got) != 0 {
		t.Errorf("usage = %v, want none", got)
	}
}
